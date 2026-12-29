package notify

import (
	"context"
	"net/http"
	"strings"
	"time"
)

// slackNotifier posts to a Slack incoming webhook.
type slackNotifier struct {
	webhookURL string
	channel    string
	client     *httpDoer
}

func newSlack(cfg map[string]string) (Notifier, error) {
	url := FieldValue(cfg, "webhook_url")
	if url == "" {
		return nil, permanentError("webhook URL is required")
	}
	if !isHTTPURL(url) {
		return nil, permanentError("webhook URL must start with http:// or https://")
	}
	channel := FieldValue(cfg, "channel")
	if channel != "" && !strings.HasPrefix(channel, "#") && !strings.HasPrefix(channel, "@") {
		channel = "#" + channel
	}
	return &slackNotifier{
		webhookURL: url,
		channel:    channel,
		client:     newHTTPDoer(20 * time.Second),
	}, nil
}

// Type implements Notifier.
func (s *slackNotifier) Type() string { return "slack" }

// Send implements Notifier.
func (s *slackNotifier) Send(ctx context.Context, msg Message) error {
	text := "*" + msg.Title + "*\n" + truncateRunes(msg.Body, 3500)
	if msg.chat != nil {
		text = "*" + slackEscape(msg.Title) + "*\n" + msg.chat.limit(3500).write("\n", slackMarkdown)
	}
	if msg.URL != "" {
		text += "\n<" + msg.URL + "|" + msg.linkLabel() + ">"
	}
	payload := map[string]any{
		"text":         text,
		"unfurl_links": false,
	}
	if s.channel != "" {
		payload["channel"] = s.channel
	}
	_, err := s.client.doJSON(ctx, http.MethodPost, s.webhookURL, nil, payload)
	return err
}
