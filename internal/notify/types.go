package notify

import "strings"

// This file is the single place that describes what each alert channel needs.
// The dashboard builds its forms from these definitions, so a field added here
// shows up in the UI without any frontend change.
//
// Every field carries three strings and they are not interchangeable: Label names
// it, Help explains what belongs in it, and Example shows one. The dashboard
// puts Help and Example behind the "?" beside the input, because a form that
// explains itself in place is a form nobody reads twice.
//
// Label, Help and Setup are also in the dashboard's catalogues, in every language
// it ships. A test in internal/web compares the English ones with these.

// Shared field definitions, reused across channel types.
var (
	fTitleTemplate = FieldSpec{
		Key:         TemplateTitleKey,
		Label:       "Custom title template",
		Placeholder: "leave empty for the default",
		Help:        "For every alert that has no title of its own. Available: %NAME% %TYPE% %TARGET% %GROUP% %TAGS% %STATUS% %MESSAGE% %LATENCY% %STATUS_CODE% %DOWN_FOR% %DOWN_SINCE% %TIME% %URL%, or a Go template.",
		Example:     "⚠️ %NAME% is %STATUS%",
	}
	fBodyTemplate = FieldSpec{
		Key:         TemplateBodyKey,
		Label:       "Custom body template",
		Placeholder: "leave empty for the default",
		Help:        "Same variables as the title template.",
		Example:     "%NAME% (%TARGET%) is %STATUS%: %MESSAGE%",
	}
)

// typeInfos describes every supported channel type.
var typeInfos = map[string]TypeInfo{
	"email": {
		Type:  "email",
		Label: "E-mail",
		Setup: []string{
			"Find the outgoing (SMTP) server of your mail provider. Its help pages list it as host, port and encryption, for example smtp.gmail.com, 587, STARTTLS.",
			"Enter the host in SMTP server. Leave Port empty to use the usual one for the encryption you pick: 587 for starttls, 465 for tls, 25 for none.",
			"Most providers want a login. Many — Gmail, Outlook, iCloud, GMX — refuse the normal account password for this and ask for an app password, which you create in the account's security settings.",
			"The sender address usually has to be the account you log in with, or an alias of it; providers reject mail from other addresses.",
			"Enter one or more recipients, separated by commas, and press Test. A test that never arrives is often in the spam folder the first time.",
		},
		Fields: []FieldSpec{
			{Key: "host", Label: "SMTP server", Required: true,
				Placeholder: "smtp.example.org",
				Help:        "Host name of the outgoing mail server, without port.",
				Example:     "smtp.gmail.com"},
			{Key: "port", Label: "Port",
				Placeholder: "587",
				Help:        "Leave empty for the usual port of the encryption below.",
				Example:     "465"},
			{Key: "security", Label: "Encryption",
				Placeholder: "starttls",
				Help:        "starttls (port 587), tls (port 465) or none (a relay on your own network).",
				Example:     "tls"},
			{Key: "username", Label: "User name",
				Help:    "Leave empty for a relay that needs no login.",
				Example: "alerts@example.org"},
			{Key: "password", Label: "Password", Secret: true,
				Help:    "Usually an app password from the provider's security settings, not the account password.",
				Example: "abcd efgh ijkl mnop"},
			{Key: "from", Label: "Sender address", Required: true,
				Placeholder: "alerts@example.org",
				Help:        "The From address. Most providers only accept the address you log in with.",
				Example:     "alerts@example.org"},
			{Key: "from_name", Label: "Sender name",
				Placeholder: "ProbeGlass",
				Help:        "The name an inbox shows instead of the bare address. Empty is ProbeGlass.",
				Example:     "Homelab"},
			{Key: "to", Label: "Recipients", Required: true,
				Placeholder: "me@example.org, you@example.org",
				Help:        "One or more addresses, separated by commas.",
				Example:     "anna@example.org, ben@example.org"},
			fTitleTemplate,
			fBodyTemplate,
		},
	},
	"homeassistant": {
		Type:  "homeassistant",
		Label: "Home Assistant",
		Setup: []string{
			"In Home Assistant open your profile (the round button at the bottom left), go to Security and create a long-lived access token at the bottom. Copy it at once; Home Assistant shows it only this one time.",
			"Paste it into Access token and enter the address you open Home Assistant with in Home Assistant URL, for example http://homeassistant.local:8123.",
			"In Service enter the notify service the alert should go to. Developer tools → Actions lists them: notify.mobile_app_<phone> for one phone, or a notify group you made for several.",
			"Switch on Tap opens dashboard to make a tap on the notification in the companion app open this sensor in ProbeGlass.",
		},
		Fields: []FieldSpec{
			{Key: "server_url", Label: "Home Assistant URL", Required: true,
				Placeholder: "http://homeassistant.local:8123",
				Help:        "The address you open Home Assistant with.",
				Example:     "http://192.168.1.20:8123"},
			{Key: "token", Label: "Access token", Required: true, Secret: true,
				Help:    "Profile → Security → Long-lived access tokens.",
				Example: "eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9…"},
			{Key: "service", Label: "Service", Required: true,
				Placeholder: "notify.mobile_app_phone",
				Help:        "A notify service: one phone, or a notify group for several.",
				Example:     "notify.family"},
			{Key: "open_dashboard", Label: "Tap opens dashboard",
				Help:    "Use \"true\" to open the sensor in ProbeGlass when the notification is tapped in the companion app. Needs PROBEGLASS_BASE_URL.",
				Example: "true"},
			fTitleTemplate,
			fBodyTemplate,
		},
	},
	"telegram": {
		Type:  "telegram",
		Label: "Telegram",
		Setup: []string{
			"Open @BotFather in Telegram and send it /newbot. It asks for a name and answers with a token.",
			"Paste that token into Bot token above and press Connect to Telegram.",
			"Open your bot with the button or the QR code and tap Start. For a group, use the group button and pick the group.",
			"Your chat appears below the token. Confirm it with Use this chat: ProbeGlass fills in the chat ID and sends a test message.",
			"Press Save. Keep the token to yourself; anyone who has it controls the bot.",
		},
		Fields: []FieldSpec{
			{Key: "bot_token", Label: "Bot token", Required: true, Secret: true,
				Placeholder: "123456:ABC-DEF...",
				Help:        "Create a bot with @BotFather and paste the token it gives you.",
				Example:     "123456789:AbCdEf…"},
			{Key: "chat_id", Label: "Chat ID", Required: true,
				Placeholder: "-1001234567890",
				Help:        "Connect to Telegram fills this in. You only need to type it for a chat that is not found, or for a bot another program uses as well.",
				Example:     "-1001987654321"},
			{Key: "thread_id", Label: "Topic / thread ID",
				Help:    "Only for groups with topics, and filled in together with the chat ID. Leave empty otherwise.",
				Example: "42"},
			{Key: "silent", Label: "Send silently",
				Help:    "Deliver without a notification sound. Use \"true\" to enable.",
				Example: "true"},
			fTitleTemplate,
			fBodyTemplate,
		},
	},
	"discord": {
		Type:  "discord",
		Label: "Discord",
		Setup: []string{
			"In Discord, open the settings of the channel that should carry the alerts.",
			"Go to Integrations → Webhooks and press New Webhook.",
			"Give it a name, pick the channel, and press Copy Webhook URL.",
			"Paste that URL into Webhook URL above. Anyone who has it can post to the channel, so it is stored as a secret here.",
		},
		Fields: []FieldSpec{
			{Key: "webhook_url", Label: "Webhook URL", Required: true, Secret: true,
				Placeholder: "https://discord.com/api/webhooks/...",
				Help:        "In Discord: Channel settings → Integrations → Webhooks → New webhook → Copy URL.",
				Example:     "https://discord.com/api/webhooks/<webhook id>/<webhook token>"},
			{Key: "username", Label: "Override username",
				Placeholder: "ProbeGlass",
				Help:        "The name the webhook posts under, instead of the one configured in Discord.",
				Example:     "Homelab watchdog"},
			fTitleTemplate,
			fBodyTemplate,
		},
	},
	"matrix": {
		Type:  "matrix",
		Label: "Matrix",
		Setup: []string{
			"Enter the base address of your homeserver, without the /_matrix path: https://matrix.example.org, not .../_matrix/client.",
			"In Element, open Settings → Help & About, expand Advanced, and reveal the Access token. Paste it into Access token above.",
			"Open the room's settings, go to Advanced, and read the Internal room ID. It starts with ! and carries a colon, like !kRcQvY:matrix.org.",
			"The account the token belongs to has to be in that room already — a room it has not joined cannot be posted to.",
			"The access token is the whole account, not just this channel. Treat it like a password.",
		},
		Fields: []FieldSpec{
			{Key: "homeserver_url", Label: "Homeserver URL", Required: true,
				Placeholder: "https://matrix.example.org",
				Help:        "Base URL of your homeserver, without /_matrix.",
				Example:     "https://matrix.org"},
			{Key: "access_token", Label: "Access token", Required: true, Secret: true,
				Help:    "Element: Settings → Help & About → Access token.",
				Example: "syt_youruser_AbCdEfGhIjKlMnOpQrStUvWx"},
			{Key: "room_id", Label: "Room ID", Required: true,
				Placeholder: "!abcdefg:homeserver.example.org",
				Help:        "Room settings → Advanced → Internal room ID.",
				Example:     "!kRcQvYtLmNpZxW:matrix.org"},
			fTitleTemplate,
			fBodyTemplate,
		},
	},
	"ntfy": {
		Type:  "ntfy",
		Label: "ntfy",
		Setup: []string{
			"Pick a topic name and subscribe to it in the ntfy app, or open your server's page with that topic in the address, so you can see what arrives.",
			"Enter it in Topic above. Leave the server URL as it is to use the public https://ntfy.sh.",
			"On the public server anyone who guesses the topic can read your alerts — a phone going down at 3 a.m. and a sensor called \"Garage\". Choose a long, unguessable name, or run your own server and enter its address.",
			"Fill in an access token only if that server asks for one.",
		},
		Fields: []FieldSpec{
			{Key: "server_url", Label: "Server URL",
				Placeholder: "https://ntfy.sh",
				Help:        "Your own ntfy server, or the public one. Leave the default for ntfy.sh.",
				Example:     "https://ntfy.example.org"},
			{Key: "topic", Label: "Topic", Required: true,
				Placeholder: "my-homelab-alerts",
				Help:        "Pick an unguessable topic name when using the public ntfy.sh server.",
				Example:     "homelab-alerts-7f3a91"},
			{Key: "token", Label: "Access token", Secret: true,
				Help:    "Only needed on a protected server (Bearer token).",
				Example: "tk_agqdpokjmyi3irb0p1nvccz1m8z2"},
			{Key: "priority", Label: "Priority",
				Placeholder: "high",
				Help:        "min, low, default, high or urgent.",
				Example:     "urgent"},
			fTitleTemplate,
			fBodyTemplate,
		},
	},
	"gotify": {
		Type:  "gotify",
		Label: "Gotify",
		Setup: []string{
			"Open your Gotify server in a browser and sign in. It is the same machine or the same LAN the dashboard runs on, usually on its own port.",
			"Go to Apps, press Create Application, and give it a name — ProbeGlass. It answers with an app token, which is the only credential this channel needs.",
			"Paste that token into App token above, and enter the server's base address in Server URL: https://gotify.example.org, without /message at the end.",
			"Install the Gotify app on the phone, sign it in to the same server, and subscribe to that application so the alerts reach you. The web interface shows the same messages.",
			"An app token can only post to its own application; it cannot read anything back. That is why this one is safer to keep than an account password.",
		},
		Fields: []FieldSpec{
			{Key: "server_url", Label: "Server URL", Required: true,
				Placeholder: "https://gotify.example.org",
				Help:        "Base address of your Gotify server, without /message.",
				Example:     "https://gotify.example.org"},
			{Key: "token", Label: "App token", Required: true, Secret: true,
				Placeholder: "A1b2C3d4E5f6...",
				Help:        "Gotify: Apps → Create Application. The token it shows is the whole credential.",
				Example:     "A1bC2dE3fG4hI5jK6lM7nO8pQ9r"},
			{Key: "priority", Label: "Priority",
				Placeholder: "8",
				Help:        "0 to 10 on Gotify's scale. Leave empty for the event's own: 8 for down, 6 for a reminder, 4 for up.",
				Example:     "8"},
			fTitleTemplate,
			fBodyTemplate,
		},
	},
	"slack": {
		Type:  "slack",
		Label: "Slack",
		Setup: []string{
			"Open https://api.slack.com/apps, press Create New App → From scratch, and pick the workspace.",
			"In the app's settings, open Incoming Webhooks and switch Activate Incoming Webhooks on.",
			"Press Add New Webhook to Workspace, pick the channel the alerts should go to, and allow it.",
			"Copy the webhook URL Slack shows and paste it here. The receiving channel is baked into that URL; fill in Channel override only to send somewhere else.",
		},
		Fields: []FieldSpec{
			{Key: "webhook_url", Label: "Webhook URL", Required: true, Secret: true,
				Placeholder: "https://hooks.slack.com/services/...",
				Help:        "Create an Incoming Webhook app in your Slack workspace.",
				Example:     "https://hooks.slack.com/services/<team id>/<channel id>/<webhook secret>"},
			{Key: "channel", Label: "Channel override",
				Placeholder: "#alerts",
				Help:        "Post to this channel instead of the one the webhook was created for.",
				Example:     "#homelab"},
			fTitleTemplate,
			fBodyTemplate,
		},
	},
	"webhook": {
		Type:  "webhook",
		Label: "Generic webhook",
		Setup: []string{
			"Enter the address on your own side that should receive the alerts and make it accept a POST.",
			"Each request carries Content-Type: application/json and the header X-ProbeGlass-Event with the event kind in it — down, up or test.",
			"With an HMAC secret set above, the body is signed with HMAC-SHA256 and the signature arrives in X-ProbeGlass-Signature, prefixed with sha256=. Compare it before you act on the body.",
			"The body carries the event, the sensor and the last result, in the same shapes /api/sensors and /api/incidents use; when the alert is about an incident, that is in it too.",
		},
		Fields: []FieldSpec{
			{Key: "url", Label: "URL", Required: true,
				Placeholder: "https://example.org/hooks/probeglass",
				Help:        "Receives a JSON POST with the event, sensor and result.",
				Example:     "https://homeassistant.local:8123/api/webhook/probeglass"},
			{Key: "method", Label: "HTTP method",
				Placeholder: "POST",
				Help:        "POST unless the receiving endpoint expects something else.",
				Example:     "PUT"},
			{Key: "hmac_secret", Label: "HMAC secret", Secret: true, Generate: true,
				Help:    "When set, the body is signed with HMAC-SHA256 and the signature is sent in X-ProbeGlass-Signature.",
				Example: "openssl rand -hex 32"},
			fTitleTemplate,
			fBodyTemplate,
		},
	},
}

// FieldValue reads a trimmed config value.
func FieldValue(cfg map[string]string, key string) string {
	return strings.TrimSpace(cfg[key])
}
