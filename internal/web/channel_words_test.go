package web

import (
	"strings"
	"testing"

	"github.com/j000k3r/probeglass/internal/notify"
)

// The words of a channel's form are written in internal/notify, for the API, and
// again in the catalogues, for the dashboard. This holds the English pair
// together and makes sure that every field has an entry to translate;
// TestEveryCatalogueCarriesEveryKey does the rest for the other languages.
func TestEveryChannelFieldHasItsWordsInTheCatalogue(t *testing.T) {
	catalogue := shippedCatalogue(t, "i18n.js")
	same := func(key, want string) {
		got, ok := catalogue[key]
		if got = strings.ReplaceAll(got, `\'`, "'"); !ok || got != want {
			t.Errorf("%s = %q, but internal/notify says %q", key, got, want)
		}
	}
	for _, info := range notify.TypeInfos() {
		same("channels.setup."+info.Type, strings.Join(info.Setup, `\n`))
		for _, field := range info.Fields {
			if field.Key == notify.TemplateTitleKey || field.Key == notify.TemplateBodyKey {
				continue // written in the message editor, not in the form
			}
			same("channels.opt."+info.Type+"."+field.Key, field.Label)
			same("channels.help."+info.Type+"."+field.Key, field.Help)
		}
	}
}
