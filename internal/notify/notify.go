// Package notify delivers alert messages to external services.
//
// Every channel type implements Notifier and registers itself in the
// constructors map. Types also publish a TypeInfo describing the fields their
// configuration needs, which the dashboard renders into a form. Adding a new
// service therefore means writing one file: the UI picks it up automatically.
package notify

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"text/template"
	"time"

	"github.com/j000k3r/probeglass/internal/lang"
	"github.com/j000k3r/probeglass/internal/model"
	"github.com/j000k3r/probeglass/internal/store"
)

// Event names the situation an alert is about.
type Event string

const (
	EventDown       Event = "down"
	EventUp         Event = "up"
	EventReminder   Event = "reminder"
	EventEscalation Event = "escalation"
	EventTest       Event = "test"
	EventReport     Event = "report"
)

// Message is a rendered alert, ready to be sent.
type Message struct {
	Event    Event
	Sensor   model.Sensor
	Result   model.Result
	Incident *model.Incident
	Title    string
	Body     string
	URL      string
	Time     time.Time
	// Report is set on EventReport: the report in parts, beside its text in Body.
	Report *Report
	// Lang is the language of the message's own words; empty is English.
	Lang string
	// Images reads an uploaded picture, for a channel that can show one.
	Images func(id int64) (mediaType string, data []byte, err error)

	edit *editing // set while the message is drawn for the editor
	chat chatText // Body with its formatting; empty for one that goes out as typed
}

// Notifier sends one message to one destination.
type Notifier interface {
	// Type reports the channel type this notifier implements.
	Type() string
	// Send delivers the message. It must respect ctx.
	Send(ctx context.Context, msg Message) error
}

// Constructor builds a notifier from a stored configuration.
type Constructor func(cfg map[string]string) (Notifier, error)

// constructors is the registry of channel types.
var constructors = map[string]Constructor{
	"telegram": func(c map[string]string) (Notifier, error) { return newTelegram(c) },
	"discord":  func(c map[string]string) (Notifier, error) { return newDiscord(c) },
	"matrix":   func(c map[string]string) (Notifier, error) { return newMatrix(c) },
	"ntfy":     func(c map[string]string) (Notifier, error) { return newNtfy(c) },
	"gotify":   func(c map[string]string) (Notifier, error) { return newGotify(c) },
	"slack":    func(c map[string]string) (Notifier, error) { return newSlack(c) },
	"webhook":  func(c map[string]string) (Notifier, error) { return newWebhook(c) },
	"email":    func(c map[string]string) (Notifier, error) { return newEmail(c) },
	"homeassistant": func(c map[string]string) (Notifier, error) {
		return newHomeAssistant(c)
	},
}

// FieldSpec describes one configuration field of a channel type.
type FieldSpec struct {
	Key      string `json:"key"`
	Label    string `json:"label"`
	Required bool   `json:"required"`
	Secret   bool   `json:"secret"`
	// Generate marks a secret the user invents and then stores on both sides,
	// such as a webhook's HMAC secret. The dashboard offers to make one; a
	// provider-issued token does not get the button, because only the provider
	// can create it.
	Generate    bool   `json:"generate,omitempty"`
	Placeholder string `json:"placeholder,omitempty"`
	Help        string `json:"help,omitempty"`
	// Example is one concrete value for the field, shown in the "?" popover
	// beside it. Placeholder is what goes inside the empty input — it has to be
	// short and readable at input width — and Help is the sentence that explains
	// what the field is for. Example is the third thing a person needs and
	// neither of the other two can carry: a real value they can pattern-match
	// against, long enough to be unambiguous and so not a placeholder.
	Example string `json:"example,omitempty"`
}

// TypeInfo describes a channel type to the dashboard.
type TypeInfo struct {
	Type      string      `json:"type"`
	Label     string      `json:"label"`
	Fields    []FieldSpec `json:"fields"`
	Templates bool        `json:"templates"`
	// Formatting is what the service can show in a text, for the message editor.
	Formatting []string `json:"formatting,omitempty"`

	// Setup is the recipe for this type: where the token comes from, where the
	// chat or the room comes from, in the order somebody does it the first time.
	//
	// It is separate from Fields on purpose. A FieldSpec explains the box it
	// belongs to — what a value looks like — and that is no help at all to
	// somebody who has never made a Telegram bot and does not know that the
	// chat id is a thing that exists. The dashboard shows this list under the
	// fields, in full, without a fold: the reader who needs it is the reader who
	// does not yet know it is worth opening.
	Setup []string `json:"setup,omitempty"`
}

// TypeInfos returns every channel type the UI should offer, in a stable order.
func TypeInfos() []TypeInfo {
	order := []string{"email", "homeassistant", "telegram", "discord", "matrix", "ntfy", "gotify", "slack", "webhook"}
	out := make([]TypeInfo, 0, len(order))
	for _, t := range order {
		if info, ok := typeInfos[t]; ok {
			info.Formatting = formatting[t]
			out = append(out, info)
		}
	}
	return out
}

// KnownType reports whether a channel type exists.
func KnownType(t string) bool {
	_, ok := constructors[t]
	return ok
}

// FieldSpecs returns the field list for a type.
func FieldSpecs(t string) []FieldSpec {
	if info, ok := typeInfos[t]; ok {
		return info.Fields
	}
	return nil
}

// IsSecret reports whether a field holds a credential.
func IsSecret(channelType, key string) bool {
	for _, f := range FieldSpecs(channelType) {
		if f.Key == key {
			return f.Secret
		}
	}
	return false
}

// ValidateChannel checks required fields and, when templates are supplied, that
// they parse. It runs before a channel is stored.
func ValidateChannel(c model.Channel) error {
	if strings.TrimSpace(c.Name) == "" {
		return errors.New("name is required")
	}
	if !KnownType(c.Type) {
		return fmt.Errorf("unsupported channel type %q", c.Type)
	}
	for _, f := range FieldSpecs(c.Type) {
		if f.Required && strings.TrimSpace(c.Config[f.Key]) == "" {
			return fmt.Errorf("%s is required", f.Label)
		}
	}
	if _, err := newFromConfig(c.Type, c.Config); err != nil {
		return err
	}
	return validateTexts(c.Config)
}

// newFromConfig instantiates a notifier, letting it validate its own config.
func newFromConfig(channelType string, cfg map[string]string) (Notifier, error) {
	ctor, ok := constructors[channelType]
	if !ok {
		return nil, fmt.Errorf("unsupported channel type %q", channelType)
	}
	return ctor(cfg)
}

// ---------------------------------------------------------------------------
// message rendering
// ---------------------------------------------------------------------------

// Template keys accepted in a channel's configuration. Either may carry an event at
// the end, as in title_template_down, and then applies to that event alone.
const (
	TemplateTitleKey = "title_template"
	TemplateBodyKey  = "body_template"
)

// StoredMarker is the placeholder the API returns in place of a stored secret
// and accepts back when the value should not change.
const StoredMarker = "__stored__"

// templateData is the value custom templates are rendered against.
type templateData struct {
	Event      string
	Sensor     model.Sensor
	Result     model.Result
	Incident   *model.Incident
	Name       string
	Type       string
	Target     string
	Group      string
	Tags       []string
	Status     string
	Error      string
	Message    string
	LatencyMS  float64
	StatusCode int
	DownFor    string
	DownSince  string
	Time       string
	URL        string

	// Vars are the values behind %NAME% and its kind, formatted for reading.
	Vars map[string]string
}

// render fills in a title and body, honouring a channel's custom templates.
func render(msg Message, cfg map[string]string, now time.Time) (string, string) {
	data := msg.data(now)
	text := func(key, part string) string {
		return executeTemplate(customText(cfg, key, msg.Event), lang.T(msg.Lang, "msg."+string(msg.Event)+"."+part), data)
	}
	return text(TemplateTitleKey, "title"), text(TemplateBodyKey, "body")
}

// own renders a single text for this message, or nothing when it is broken.
func (msg Message) own(text string) string {
	if msg.edit != nil {
		return msg.edit.tokenise(text)
	}
	data := msg.data(msg.Time)
	out, _ := renderTemplate(templateSource(text, data.Vars), data)
	return out
}

// These stand for the weekly report and for the table of details in a text that is
// about to be formatted.
const (
	reportMark = "\x1e"
	factsMark  = "\x1d"
)

// rich is own for a text that will be formatted: the values in it are protected, so
// only what the person wrote can be a link or a picture.
func (msg Message) rich(text string) string {
	if msg.edit != nil {
		marks := map[string]string{"%FACTS%": factsMark}
		if msg.Report != nil {
			marks = map[string]string{"%REPORT%": reportMark}
		}
		return msg.edit.tokenise(variablePattern.ReplaceAllStringFunc(text, func(m string) string {
			return firstNonEmpty(marks[strings.ToUpper(m)], m)
		}))
	}
	data := msg.data(msg.Time)
	for _, field := range []*string{&data.Name, &data.Type, &data.Target, &data.Group, &data.Error, &data.Message,
		&data.DownFor, &data.DownSince, &data.Time, &data.URL,
		&data.Sensor.Name, &data.Sensor.Target, &data.Sensor.Group, &data.Result.Message} {
		*field = protect(*field)
	}
	tags := make([]string, len(data.Tags))
	for i, tag := range data.Tags {
		tags[i] = protect(tag)
	}
	data.Tags, data.Sensor.Tags = tags, tags
	if data.Incident != nil {
		inc := *data.Incident
		inc.Cause, inc.AckNote, inc.AckedBy = protect(inc.Cause), protect(inc.AckNote), protect(inc.AckedBy)
		data.Incident = &inc
	}
	for name, value := range data.Vars {
		data.Vars[name] = protect(value)
	}
	if msg.Report != nil {
		data.Vars["REPORT"] = reportMark
	} else {
		data.Vars["FACTS"] = factsMark
	}
	out, _ := renderTemplate(templateSource(text, data.Vars), data)
	return out
}

// data is what the message's texts are rendered against.
func (msg Message) data(now time.Time) templateData {
	data := templateData{
		Event:      string(msg.Event),
		Sensor:     msg.Sensor,
		Result:     msg.Result,
		Incident:   msg.Incident,
		Name:       msg.Sensor.Name,
		Type:       string(msg.Sensor.Type),
		Target:     model.RedactTarget(msg.Sensor.Target),
		Group:      msg.Sensor.Group,
		Tags:       msg.Sensor.Tags,
		Message:    firstNonEmpty(msg.Result.Message, lang.T(msg.Lang, "fallback.failed")),
		LatencyMS:  msg.Result.LatencyMS,
		StatusCode: msg.Result.StatusCode,
		Time:       lang.Time(msg.Lang, now),
		URL:        msg.URL,
	}
	data.Sensor.Target = data.Target
	switch msg.Event {
	case EventUp:
		data.Status = "up"
	case EventTest:
		data.Status = "test"
	case EventReport:
		data.Status = "report"
	default:
		data.Status = "down"
	}
	if msg.Incident != nil {
		data.DownSince = lang.Time(msg.Lang, msg.Incident.StartedAt)
		data.DownFor = humanDuration(now.Sub(msg.Incident.StartedAt))
	} else if msg.Event != EventUp && !msg.Result.Success {
		data.DownSince = lang.Time(msg.Lang, now)
	}

	data.Vars = variables(msg, data)
	return data
}

// variables fills in what stands between percent signs in a text. A value that says
// nothing is empty, which makes its line go away: no ping answers with a status code.
func variables(msg Message, data templateData) map[string]string {
	vars := map[string]string{
		"NAME": data.Name, "TYPE": data.Type, "TARGET": data.Target, "GROUP": data.Group,
		"TAGS": strings.Join(data.Tags, ", "), "MESSAGE": data.Message,
		"STATUS":     lang.T(msg.Lang, "status."+data.Status),
		"DOWN_SINCE": data.DownSince, "DOWN_FOR": data.DownFor, "TIME": data.Time, "URL": data.URL,
	}
	if data.StatusCode > 0 {
		vars["STATUS_CODE"] = strconv.Itoa(data.StatusCode)
	}
	if msg.Result.Success {
		vars["LATENCY"] = fmt.Sprintf("%.0f ms", data.LatencyMS)
	}
	if r := msg.Report; r != nil {
		vars["REPORT"], vars["PERIOD"], vars["UPTIME"] = r.Body, r.Period, r.Uptime
		vars["SENSORS"], vars["OUTAGES"], vars["DOWNTIME"] = strconv.Itoa(r.Sensors), strconv.Itoa(r.Outages), r.Downtime
		vars["HEADLINE"], vars["SUMMARY"] = r.Headline, r.Summary
	} else {
		vars["FACTS"] = factsText(msg.facts())
	}
	return vars
}

// executeTemplate renders a channel's own text, or the built-in one when there is
// none or when it is broken. A broken custom template must not lose the alert, and
// it must not leak the template source either: a parse error, an execution error
// and a text that comes out empty all fall back.
func executeTemplate(custom, fallback string, data templateData) string {
	if custom != "" {
		if out, ok := renderTemplate(templateSource(custom, data.Vars), data); ok && out != "" {
			return out
		}
	}
	out, _ := renderTemplate(templateSource(fallback, data.Vars), data)
	return out
}

// renderTemplate executes src against data, reporting whether it worked.
func renderTemplate(src string, data templateData) (string, bool) {
	t, err := template.New("msg").Parse(src)
	if err != nil {
		return "", false
	}
	var sb strings.Builder
	if err := t.Execute(&sb, data); err != nil {
		return "", false
	}
	return strings.TrimSpace(sb.String()), true
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// humanDuration renders a downtime duration for a human.
func humanDuration(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm %ds", int(d.Minutes()), int(d.Seconds())%60)
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh %dm", int(d.Hours()), int(d.Minutes())%60)
	default:
		return fmt.Sprintf("%dd %dh", int(d.Hours())/24, int(d.Hours())%24)
	}
}

// ---------------------------------------------------------------------------
// dispatcher
// ---------------------------------------------------------------------------

// Dispatcher renders and delivers alerts.
type Dispatcher struct {
	store     *store.Store
	log       *slog.Logger
	baseURL   string
	client    *httpDoer
	mu        sync.Mutex
	lastError map[int64]string
}

// NewDispatcher builds a dispatcher. baseURL is used to link back to the
// dashboard from an alert and may be empty.
func NewDispatcher(st *store.Store, log *slog.Logger, baseURL string) *Dispatcher {
	if log == nil {
		log = slog.Default()
	}
	return &Dispatcher{
		store:     st,
		log:       log,
		baseURL:   strings.TrimRight(baseURL, "/"),
		client:    newHTTPDoer(15 * time.Second),
		lastError: map[int64]string{},
	}
}

// Notify sends an alert for a sensor to every channel assigned to it. It is
// expected to be called from a goroutine: delivery must never stall the
// scheduler.
func (d *Dispatcher) Notify(ctx context.Context, sensor model.Sensor, ev Event, res model.Result, inc *model.Incident) {
	channels, err := d.store.ChannelsForSensor(ctx, sensor.ID)
	if err != nil {
		d.log.Error("load alert channels", "sensor", sensor.Name, "error", err)
		return
	}
	d.notifyChannels(ctx, sensor, ev, res, inc, channels)
}

// NotifyEscalation sends the one escalation message an incident gets, to the
// second channel list. It is the same delivery path with a different event and
// a different set of destinations.
func (d *Dispatcher) NotifyEscalation(ctx context.Context, sensor model.Sensor, res model.Result, inc *model.Incident) {
	channels, err := d.store.EscalationChannelsForSensor(ctx, sensor.ID)
	if err != nil {
		d.log.Error("load escalation channels", "sensor", sensor.Name, "error", err)
		return
	}
	d.notifyChannels(ctx, sensor, EventEscalation, res, inc, channels)
}

func (d *Dispatcher) notifyChannels(ctx context.Context, sensor model.Sensor, ev Event, res model.Result, inc *model.Incident, channels []model.Channel) {
	if len(channels) == 0 {
		d.log.Debug("no alert channels assigned", "sensor", sensor.Name, "event", ev)
		return
	}

	url := ""
	if d.baseURL != "" {
		url = fmt.Sprintf("%s/#/sensor/%d", d.baseURL, sensor.ID)
	}
	base := Message{
		Event:    ev,
		Sensor:   sensor,
		Result:   res,
		Incident: inc,
		URL:      url,
		Time:     time.Now().UTC(),
	}

	var wg sync.WaitGroup
	for _, ch := range channels {
		wg.Add(1)
		go func(ch model.Channel) {
			defer wg.Done()
			d.deliver(ctx, ch, base)
		}(ch)
	}
	wg.Wait()
}

// deliver sends one message through one channel.
func (d *Dispatcher) deliver(ctx context.Context, ch model.Channel, msg Message) {
	n, err := newFromConfig(ch.Type, ch.Config)
	if err != nil {
		d.log.Error("build notifier", "channel", ch.Name, "type", ch.Type, "error", err)
		return
	}
	msg.Lang, msg.Images = d.Language(ctx, ch), d.Images(ctx)
	msg.compose(ch.Type, ch.Config)

	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	var lastErr error
	for attempt := 1; attempt <= 3; attempt++ {
		if lastErr = n.Send(ctx, msg); lastErr == nil {
			d.clearError(ch.ID)
			d.log.Info("alert sent",
				"channel", ch.Name, "type", ch.Type,
				"sensor", msg.Sensor.Name, "event", msg.Event)
			return
		}
		if ctx.Err() != nil || !isRetryable(lastErr) {
			break
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Duration(attempt) * time.Second):
		}
	}
	d.setError(ch.ID, lastErr.Error())
	d.log.Error("alert delivery failed",
		"channel", ch.Name, "type", ch.Type,
		"sensor", msg.Sensor.Name, "event", msg.Event, "error", lastErr)
}

// SendTest delivers a test message, used by the "Send test" button.
func (d *Dispatcher) SendTest(ctx context.Context, ch model.Channel, sensor model.Sensor, res model.Result) error {
	n, err := newFromConfig(ch.Type, ch.Config)
	if err != nil {
		return err
	}
	url := ""
	if d.baseURL != "" {
		url = d.baseURL
	}
	msg := Message{
		Event:  EventTest,
		Sensor: sensor,
		Result: res,
		URL:    url,
		Time:   time.Now().UTC(),
	}
	msg.Lang, msg.Images = d.Language(ctx, ch), d.Images(ctx)
	msg.compose(ch.Type, ch.Config)

	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := n.Send(ctx, msg); err != nil {
		d.setError(ch.ID, err.Error())
		return err
	}
	d.clearError(ch.ID)
	return nil
}

// SendReport delivers the weekly report to channels, each in its own language:
// build writes it in the one it is given. Only a channel's texts for the report
// apply; the general ones are written for one sensor's alert, and a report is about
// all of them. It returns the joined errors of the channels that failed; the others
// still get the report.
func (d *Dispatcher) SendReport(ctx context.Context, channels []model.Channel, build func(code string) Report) error {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	var (
		mu   sync.Mutex
		errs []error
		wg   sync.WaitGroup
	)
	for _, ch := range channels {
		wg.Add(1)
		go func(ch model.Channel) {
			defer wg.Done()
			n, err := newFromConfig(ch.Type, ch.Config)
			if err == nil {
				msg := Message{Event: EventReport, URL: d.baseURL, Time: time.Now().UTC(), Lang: d.Language(ctx, ch), Images: d.Images(ctx)}
				report := build(msg.Lang)
				msg.Report = &report
				msg.compose(ch.Type, ch.Config)
				err = n.Send(ctx, msg)
			}
			if err != nil {
				d.setError(ch.ID, err.Error())
				mu.Lock()
				errs = append(errs, fmt.Errorf("%s: %w", ch.Name, err))
				mu.Unlock()
				return
			}
			d.clearError(ch.ID)
		}(ch)
	}
	wg.Wait()
	return errors.Join(errs...)
}

// Images reads uploaded pictures out of the database.
func (d *Dispatcher) Images(ctx context.Context) func(id int64) (string, []byte, error) {
	return func(id int64) (string, []byte, error) {
		ic, data, err := d.store.GetIcon(ctx, id)
		return ic.MediaType, data, err
	}
}

// LastError reports the most recent delivery error for a channel, if any.
func (d *Dispatcher) LastError(channelID int64) string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.lastError[channelID]
}

func (d *Dispatcher) setError(channelID int64, msg string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.lastError[channelID] = msg
}

func (d *Dispatcher) clearError(channelID int64) {
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.lastError, channelID)
}

// Errors reports every channel that currently has a delivery error.
func (d *Dispatcher) Errors() map[int64]string {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make(map[int64]string, len(d.lastError))
	for k, v := range d.lastError {
		out[k] = v
	}
	return out
}

// isRetryable decides whether a failed delivery is worth another attempt.
func isRetryable(err error) bool {
	var se *sendError
	if errors.As(err, &se) {
		return se.retryable
	}
	return false
}

// sendError wraps a delivery failure and records whether retrying could help.
type sendError struct {
	status    int
	retryable bool
	msg       string
}

func (e *sendError) Error() string {
	if e.status > 0 {
		return fmt.Sprintf("HTTP %d: %s", e.status, e.msg)
	}
	return e.msg
}

func retryableError(format string, args ...any) error {
	return &sendError{retryable: true, msg: fmt.Sprintf(format, args...)}
}

func permanentError(format string, args ...any) error {
	return &sendError{retryable: false, msg: fmt.Sprintf(format, args...)}
}

func statusError(status int, body string) error {
	// 429 and 5xx are worth retrying; 4xx usually means a bad token.
	return &sendError{
		status:    status,
		retryable: status == 429 || status >= 500,
		msg:       truncate(strings.TrimSpace(body), 200),
	}
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
