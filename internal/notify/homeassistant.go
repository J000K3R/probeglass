package notify

import (
	"context"
	"net/http"
	"regexp"
	"strings"
	"time"
)

// homeAssistantNotifier calls a notify service in Home Assistant, such as
// notify.mobile_app_pixel or a notify group. Home Assistant then delivers the
// alert through whatever that service stands for: the companion app, a
// speaker, a group of phones.
type homeAssistantNotifier struct {
	server  string
	token   string
	service string
	link    bool
	client  *httpDoer
}

var haServiceName = regexp.MustCompile(`^[a-z0-9_]+$`)

func newHomeAssistant(cfg map[string]string) (Notifier, error) {
	server := strings.TrimRight(FieldValue(cfg, "server_url"), "/")
	if server == "" {
		return nil, permanentError("Home Assistant URL is required")
	}
	if !isHTTPURL(server) {
		return nil, permanentError("Home Assistant URL must start with http:// or https://")
	}
	token := FieldValue(cfg, "token")
	if token == "" {
		return nil, permanentError("access token is required")
	}
	service := strings.ToLower(FieldValue(cfg, "service"))
	service = strings.TrimPrefix(service, "notify.")
	if !haServiceName.MatchString(service) {
		return nil, permanentError("service must be a notify service such as notify.mobile_app_phone")
	}
	return &homeAssistantNotifier{
		server:  server,
		token:   token,
		service: service,
		link:    boolField(cfg, "open_dashboard"),
		client:  newHTTPDoer(20 * time.Second),
	}, nil
}

// Type implements Notifier.
func (h *homeAssistantNotifier) Type() string { return "homeassistant" }

// Send implements Notifier.
func (h *homeAssistantNotifier) Send(ctx context.Context, msg Message) error {
	payload := map[string]any{
		"title":   msg.Title,
		"message": msg.Body,
	}
	if h.link && msg.URL != "" {
		// url is what the iOS companion app opens on a tap, clickAction the
		// Android one. Other notify platforms ignore both.
		payload["data"] = map[string]any{"url": msg.URL, "clickAction": msg.URL}
	}
	_, err := h.client.doJSON(ctx, http.MethodPost,
		h.server+"/api/services/notify/"+h.service,
		map[string]string{"Authorization": "Bearer " + h.token},
		payload)
	return err
}
