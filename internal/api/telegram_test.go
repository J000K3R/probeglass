package api

import (
	"net/http"
	"testing"
)

// TestTelegramConnectRefusesWhatIsNoToken stays on this side of the network: what
// Telegram answers is tested in internal/notify.
func TestTelegramConnectRefusesWhatIsNoToken(t *testing.T) {
	h := newHarness(t)
	h.setup()
	origin := map[string]string{"Origin": h.http.URL}
	for _, path := range []string{"connect", "chats", "connect?id=999"} {
		resp := h.do(http.MethodPost, "/api/channels/telegram/"+path, map[string]any{"bot_token": "nonsense"}, origin)
		resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: status = %d, want 400", path, resp.StatusCode)
		}
	}
}
