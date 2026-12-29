package notify

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Telegram names a chat by a number nobody is ever shown, so nobody can be asked
// for it. What a person can do is press Start in their bot. This file is the other
// half of that: who the bot is, and which chats have spoken to it.

// telegramAPI is where the Bot API lives. It is a variable for the tests.
var telegramAPI = "https://api.telegram.org"

var (
	// ErrTelegramToken is a token that cannot be one, or that Telegram does not know.
	ErrTelegramToken = errors.New("Telegram does not know this bot token") //nolint:staticcheck // a proper noun
	// ErrTelegramBusy is a bot whose messages another program already collects.
	// Telegram hands them to one reader only.
	ErrTelegramBusy = errors.New("another program already receives the messages of this bot")
)

// telegramToken is what @BotFather hands out. It becomes part of the URL, so
// anything else must not get that far.
var telegramToken = regexp.MustCompile(`^[0-9]+:[A-Za-z0-9_-]+$`)

// TelegramBot is the bot a token belongs to.
type TelegramBot struct {
	Name     string `json:"name"`
	Username string `json:"username"`
}

// TelegramChat is one place the bot can write to.
type TelegramChat struct {
	ID       string `json:"id"`
	ThreadID string `json:"thread_id,omitempty"` // a topic of a forum group
	Type     string `json:"type"`                // private, group, supergroup or channel
	Title    string `json:"title"`
	Topic    string `json:"topic,omitempty"`
	Username string `json:"username,omitempty"`
	// Matched is set when the chat was opened with the link made for this very
	// setup. Anybody can write to a bot, so this is what tells the person setting
	// it up from a stranger who found it.
	Matched bool `json:"matched"`
}

// TelegramIdentity asks Telegram whose token this is.
func TelegramIdentity(ctx context.Context, token string) (TelegramBot, error) {
	var me struct {
		FirstName string `json:"first_name"`
		Username  string `json:"username"`
	}
	if err := telegramCall(ctx, token, "getMe", nil, &me); err != nil {
		return TelegramBot{}, err
	}
	return TelegramBot{Name: me.FirstName, Username: me.Username}, nil
}

type telegramAPIChat struct {
	ID        int64  `json:"id"`
	Type      string `json:"type"`
	Title     string `json:"title"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
	Username  string `json:"username"`
}

type telegramMessage struct {
	Chat         telegramAPIChat `json:"chat"`
	Text         string          `json:"text"`
	ThreadID     int64           `json:"message_thread_id"`
	InTopic      bool            `json:"is_topic_message"`
	MigrateTo    int64           `json:"migrate_to_chat_id"`
	TopicCreated *struct {
		Name string `json:"name"`
	} `json:"forum_topic_created"`
	ReplyTo *telegramMessage `json:"reply_to_message"`
}

type telegramUpdate struct {
	Message     *telegramMessage `json:"message"`
	ChannelPost *telegramMessage `json:"channel_post"`
	Member      *struct {
		Chat telegramAPIChat `json:"chat"`
		New  struct {
			Status string `json:"status"`
		} `json:"new_chat_member"`
	} `json:"my_chat_member"`
}

// TelegramChats lists the chats that wrote to the bot or let it in during the last
// 24 hours, which is as long as Telegram keeps that. Those opened with code come
// first, then the most recent.
func TelegramChats(ctx context.Context, token, code string) ([]TelegramChat, error) {
	var updates []telegramUpdate
	// A negative offset reads from the end of the queue. Counting from the start
	// would hide a new chat behind the first hundred messages of a busy group.
	err := telegramCall(ctx, token, "getUpdates", url.Values{"offset": {"-100"}, "limit": {"100"}, "timeout": {"0"}}, &updates)
	if err != nil {
		return nil, err
	}
	return telegramChatsIn(updates, code), nil
}

func telegramChatsIn(updates []telegramUpdate, code string) []TelegramChat {
	type place struct{ chat, thread int64 }
	matched, gone, seen := map[place]bool{}, map[int64]bool{}, map[place]bool{}
	var found []TelegramChat

	add := func(c telegramAPIChat, thread int64, topic string) {
		p := place{c.ID, thread}
		if c.ID == 0 || gone[c.ID] || seen[p] {
			return
		}
		seen[p] = true
		title := c.Title
		if title == "" {
			title = strings.TrimSpace(c.FirstName + " " + c.LastName)
		}
		out := TelegramChat{ID: strconv.FormatInt(c.ID, 10), Type: c.Type, Title: title, Topic: topic, Username: c.Username}
		if thread != 0 {
			out.ThreadID = strconv.FormatInt(thread, 10)
		}
		found = append(found, out)
	}

	// Newest first: what happened last decides whether the bot is still in a chat.
	for i := len(updates) - 1; i >= 0; i-- {
		u := updates[i]
		if m := u.Member; m != nil {
			if m.New.Status == "left" || m.New.Status == "kicked" {
				if !seen[place{m.Chat.ID, 0}] {
					gone[m.Chat.ID] = true
				}
				continue
			}
			add(m.Chat, 0, "")
			continue
		}
		m := u.Message
		if m == nil {
			m = u.ChannelPost
		}
		if m == nil {
			continue
		}
		if m.MigrateTo != 0 {
			gone[m.Chat.ID] = true // the group lives on under a new number
			continue
		}
		var thread int64
		var topic string
		if m.InTopic && m.Chat.Type == "supergroup" {
			thread = m.ThreadID
			if m.TopicCreated != nil {
				topic = m.TopicCreated.Name
			} else if m.ReplyTo != nil && m.ReplyTo.TopicCreated != nil {
				topic = m.ReplyTo.TopicCreated.Name
			}
		}
		if startedWith(m.Text, code) {
			matched[place{m.Chat.ID, thread}] = true
		}
		add(m.Chat, thread, topic)
	}

	out := make([]TelegramChat, 0, len(found))
	var rest []TelegramChat
	for _, c := range found {
		id, _ := strconv.ParseInt(c.ID, 10, 64)
		thread, _ := strconv.ParseInt(c.ThreadID, 10, 64)
		if c.Matched = matched[place{id, thread}]; c.Matched {
			out = append(out, c)
		} else {
			rest = append(rest, c)
		}
	}
	return append(out, rest...)
}

// startedWith reports whether text is what Telegram sends when the Start button
// behind a link with this code is pressed: "/start code", "/start@bot code" in a group.
func startedWith(text, code string) bool {
	command, rest, _ := strings.Cut(text, " ")
	return code != "" && strings.TrimSpace(rest) == code &&
		(command == "/start" || strings.HasPrefix(command, "/start@"))
}

// telegramCall asks the Bot API one question. The token is part of the URL, so no
// error from here may carry the URL.
func telegramCall(ctx context.Context, token, method string, query url.Values, into any) error {
	if !telegramToken.MatchString(token) {
		return ErrTelegramToken
	}
	client := newHTTPDoer(15 * time.Second)
	defer client.client.CloseIdleConnections()
	client.maxBody = 8 << 20 // a hundred messages, not one short answer
	body, err := client.do(ctx, http.MethodGet, telegramAPI+"/bot"+token+"/"+method+"?"+query.Encode(), nil, "", nil)
	if err != nil {
		var se *sendError
		if errors.As(err, &se) {
			switch se.status {
			case http.StatusUnauthorized, http.StatusNotFound:
				return ErrTelegramToken
			case http.StatusConflict:
				return ErrTelegramBusy
			}
		}
		return err
	}
	var answer struct {
		OK     bool            `json:"ok"`
		Result json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal(body, &answer); err != nil || !answer.OK {
		return permanentError("Telegram gave an answer that cannot be read")
	}
	if err := json.Unmarshal(answer.Result, into); err != nil {
		return permanentError("Telegram gave an answer that cannot be read")
	}
	return nil
}
