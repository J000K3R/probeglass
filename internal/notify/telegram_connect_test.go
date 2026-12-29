package notify

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

// fakeTelegram answers every Bot API call with one status and body.
func fakeTelegram(t *testing.T, status int, body string) *string {
	t.Helper()
	var asked string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = r.URL.String()
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	before := telegramAPI
	telegramAPI = srv.URL
	t.Cleanup(func() { telegramAPI = before; srv.Close() })
	return &asked
}

func TestTelegramChats(t *testing.T) {
	const updates = `[
	  {"message":{"chat":{"id":7,"type":"private","first_name":"Old","last_name":"Friend"},"text":"/start CODE"}},
	  {"my_chat_member":{"chat":{"id":-20,"type":"group","title":"Left"},"new_chat_member":{"status":"member"}}},
	  {"message":{"chat":{"id":-20,"type":"group","title":"Left"},"text":"hi"}},
	  {"my_chat_member":{"chat":{"id":-20,"type":"group","title":"Left"},"new_chat_member":{"status":"left"}}},
	  {"my_chat_member":{"chat":{"id":-21,"type":"group","title":"Back"},"new_chat_member":{"status":"kicked"}}},
	  {"my_chat_member":{"chat":{"id":-21,"type":"group","title":"Back"},"new_chat_member":{"status":"member"}}},
	  {"message":{"chat":{"id":-30,"type":"group","title":"Grown"},"migrate_to_chat_id":-10030}},
	  {"message":{"chat":{"id":-10030,"type":"supergroup","title":"Grown"},"text":"/start@my_bot OTHER"}},
	  {"message":{"chat":{"id":-10040,"type":"supergroup","title":"Forum"},"is_topic_message":true,"message_thread_id":5,
	    "text":"x","reply_to_message":{"forum_topic_created":{"name":"Alerts"}}}},
	  {"channel_post":{"chat":{"id":-10050,"type":"channel","title":"News","username":"news"},"text":"x"}},
	  {"edited_message":{}},
	  {"message":{"chat":{"id":8,"type":"private","first_name":"Stranger"},"text":"/start"}}
	]`
	asked := fakeTelegram(t, http.StatusOK, `{"ok":true,"result":`+updates+`}`)

	got, err := TelegramChats(context.Background(), "1:A", "CODE")
	if err != nil {
		t.Fatal(err)
	}
	want := []TelegramChat{
		{ID: "7", Type: "private", Title: "Old Friend", Matched: true},
		{ID: "8", Type: "private", Title: "Stranger"},
		{ID: "-10050", Type: "channel", Title: "News", Username: "news"},
		{ID: "-10040", ThreadID: "5", Type: "supergroup", Title: "Forum", Topic: "Alerts"},
		{ID: "-10030", Type: "supergroup", Title: "Grown"},
		{ID: "-21", Type: "group", Title: "Back"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("chats:\n got %+v\nwant %+v", got, want)
	}
	if !strings.HasPrefix(*asked, "/bot1:A/getUpdates?") || !strings.Contains(*asked, "offset=-100") {
		t.Errorf("asked %q", *asked)
	}

	// Without a code nobody is matched, not everybody.
	for _, c := range telegramChatsIn([]telegramUpdate{{Message: &telegramMessage{Chat: telegramAPIChat{ID: 1}, Text: "/start"}}}, "") {
		if c.Matched {
			t.Error("a chat matched an empty code")
		}
	}
}

// TestTelegramChatsReadsLongAnswers: a hundred long messages are far more than the
// few kilobytes the other senders read of an answer.
func TestTelegramChatsReadsLongAnswers(t *testing.T) {
	var u []map[string]any
	for i := range 100 {
		u = append(u, map[string]any{"message": map[string]any{
			"chat": map[string]any{"id": i + 1, "type": "private"}, "text": strings.Repeat("ü", 4096)}})
	}
	body, err := json.Marshal(map[string]any{"ok": true, "result": u})
	if err != nil {
		t.Fatal(err)
	}
	fakeTelegram(t, http.StatusOK, string(body))
	got, err := TelegramChats(context.Background(), "1:A", "")
	if err != nil || len(got) != 100 {
		t.Errorf("%d chats, %v", len(got), err)
	}
}

func TestTelegramConnectErrors(t *testing.T) {
	const token = "123456:AAHsupersecrettoken"
	for _, c := range []struct {
		status int
		want   error
	}{
		{http.StatusUnauthorized, ErrTelegramToken},
		{http.StatusNotFound, ErrTelegramToken},
		{http.StatusConflict, ErrTelegramBusy},
		{http.StatusBadGateway, nil},
		{http.StatusOK, nil}, // and no JSON
	} {
		fakeTelegram(t, c.status, "no")
		_, err := TelegramIdentity(context.Background(), token)
		if err == nil || (c.want != nil && !errors.Is(err, c.want)) {
			t.Errorf("%d: %v, want %v", c.status, err, c.want)
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := TelegramIdentity(ctx, token); err == nil || strings.Contains(err.Error(), "secret") {
		t.Errorf("no error, or one with the token: %v", err)
	}

	// What is no token never becomes part of an address.
	asked := fakeTelegram(t, http.StatusOK, `{"ok":true,"result":{}}`)
	for _, bad := range []string{"", "abc", "1:A/../../x", "1:A?x=", "1:A\n", " 1:A"} {
		if _, err := TelegramIdentity(context.Background(), bad); !errors.Is(err, ErrTelegramToken) {
			t.Errorf("%q: %v", bad, err)
		}
	}
	if *asked != "" {
		t.Errorf("Telegram was asked %q", *asked)
	}
}
