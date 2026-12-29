package api

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"net/http"

	"rsc.io/qr"

	"github.com/j000k3r/probeglass/internal/model"
	"github.com/j000k3r/probeglass/internal/notify"
)

type telegramInput struct {
	BotToken string `json:"bot_token"`
	Code     string `json:"code"`
}

// telegramToken reads the request and puts the stored token back when the form
// only holds its marker. It answers the request itself when that fails.
func (s *Server) telegramToken(w http.ResponseWriter, r *http.Request) (telegramInput, bool) {
	var in telegramInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body: %s", err.Error())
		return in, false
	}
	ch := model.Channel{Type: "telegram", Config: map[string]string{"bot_token": in.BotToken}}
	if id := r.URL.Query().Get("id"); id != "" {
		if existing, err := s.store.GetChannel(r.Context(), parseInt64(id)); err == nil && existing.Type == ch.Type {
			ch = unmaskChannel(ch, existing)
		}
	}
	in.BotToken = notify.FieldValue(ch.Config, "bot_token")
	return in, true
}

func (s *Server) failTelegram(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, notify.ErrTelegramToken):
		writeError(w, http.StatusBadRequest, "%s", err.Error())
	case errors.Is(err, notify.ErrTelegramBusy):
		writeError(w, http.StatusConflict, "%s", err.Error())
	default:
		// The status says that Telegram was not reached, and the dashboard puts that
		// into words, so the message is the reason alone.
		s.fail(w, err, http.StatusBadGateway, "%s", err.Error())
	}
}

// handleTelegramConnect answers whose token this is and with which links the bot is
// opened. The code in the links comes back with the Start button, which is how the
// chat of the person at this dashboard is told from anybody else's.
func (s *Server) handleTelegramConnect(w http.ResponseWriter, r *http.Request) {
	in, ok := s.telegramToken(w, r)
	if !ok {
		return
	}
	bot, err := notify.TelegramIdentity(r.Context(), in.BotToken)
	if err != nil {
		s.failTelegram(w, err)
		return
	}
	code := rand.Text()
	link := "https://t.me/" + bot.Username
	image, err := qr.Encode(link+"?start="+code, qr.M)
	if err != nil {
		s.fail(w, err, http.StatusInternalServerError, "could not encode the QR image")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"bot":        bot,
		"code":       code,
		"chat_link":  link + "?start=" + code,
		"group_link": link + "?startgroup=" + code,
		"qr":         "data:image/png;base64," + base64.StdEncoding.EncodeToString(image.PNG()),
	})
}

// handleTelegramChats answers which chats have spoken to the bot. The dashboard asks
// every few seconds while somebody is looking for theirs.
func (s *Server) handleTelegramChats(w http.ResponseWriter, r *http.Request) {
	in, ok := s.telegramToken(w, r)
	if !ok {
		return
	}
	chats, err := notify.TelegramChats(r.Context(), in.BotToken, in.Code)
	if err != nil {
		s.failTelegram(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"chats": chats})
}
