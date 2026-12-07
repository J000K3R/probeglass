package sensor

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/j000k3r/probeglass/internal/model"
)

// DockerUpdatesProber reports containers whose image has a newer build in its
// registry under the same tag: the container runs nextcloud:latest, and
// latest in the registry now points at something else.
//
// It compares digests and nothing more. It reads the image a container runs
// from the Docker socket, asks the registry which manifest the tag points at
// now (a HEAD request, which Docker Hub does not count against the pull limit),
// and reports a container when none of the image's known digests is that one.
// It never pulls, never restarts, never changes anything.
//
// The target is "*" for every running container, or a comma-separated list of
// container names.
//
// Options:
//
//	socket   path to the Docker socket, default /var/run/docker.sock
//	ignore   comma-separated container names to leave out
//	alert    an available update is a problem (default: reported, not a problem)
type DockerUpdatesProber struct{}

// Type implements Prober.
func (DockerUpdatesProber) Type() model.SensorType { return model.SensorDockerUpdates }

// Validate implements Prober.
func (DockerUpdatesProber) Validate(c model.Sensor) error {
	target := strings.TrimSpace(c.Target)
	if target == "" {
		return errors.New(`target is required: "*" for every container, or container names`)
	}
	if target != "*" && strings.ContainsAny(target, "/?#") {
		return fmt.Errorf("target must be \"*\" or container names, got %q", target)
	}
	if socket := strings.TrimSpace(c.Options.Str("socket", defaultDockerSocket)); !strings.HasPrefix(socket, "/") {
		return fmt.Errorf("socket must be an absolute path, got %q", socket)
	}
	if c.Interval > 0 && c.Interval < 900 {
		return errors.New("check for updates at most every 15 minutes (interval 900 or more); registries limit how often they may be asked")
	}
	return nil
}

// dockerUpdate is what one container's check found.
type dockerUpdate struct {
	name    string
	image   string
	update  bool
	skipped string // why it could not be checked; empty when it was
}

// Run implements Prober.
func (DockerUpdatesProber) Run(ctx context.Context, c model.Sensor) Outcome {
	socket := strings.TrimSpace(c.Options.Str("socket", defaultDockerSocket))
	docker := dockerSocketClient(socket)
	start := time.Now()

	var list []struct {
		Names   []string `json:"Names"`
		Image   string   `json:"Image"`
		ImageID string   `json:"ImageID"`
	}
	if err := dockerGetJSON(ctx, docker, "/containers/json", &list); err != nil {
		return Errf(time.Since(start), "%s", describeDockerError(err, socket))
	}

	want := map[string]bool{}
	if t := strings.TrimSpace(c.Target); t != "*" {
		for _, n := range strings.Split(t, ",") {
			if n = strings.TrimSpace(n); n != "" {
				want[n] = true
			}
		}
	}
	ignore := map[string]bool{}
	for _, n := range strings.Split(c.Options.Str("ignore", ""), ",") {
		if n = strings.TrimSpace(n); n != "" {
			ignore[n] = true
		}
	}

	type job struct {
		name, image, imageID string
	}
	var jobs []job
	found := map[string]bool{}
	for _, ct := range list {
		name := ""
		if len(ct.Names) > 0 {
			name = strings.TrimPrefix(ct.Names[0], "/")
		}
		if ignore[name] || (len(want) > 0 && !want[name]) {
			continue
		}
		found[name] = true
		jobs = append(jobs, job{name, ct.Image, ct.ImageID})
	}
	for n := range want {
		if !found[n] {
			return Errf(time.Since(start), "no running container named %q", n)
		}
	}
	if len(jobs) == 0 {
		return Outcome{Success: true, Latency: time.Since(start), Message: "no running containers to check"}
	}

	reg := &registryClient{http: &http.Client{Timeout: 20 * time.Second}, tokens: map[string]string{}, scheme: newRegistryScheme}
	results := make([]dockerUpdate, len(jobs))
	remote := map[string]*remoteDigest{} // one registry question per image reference
	var mu sync.Mutex
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for i, j := range jobs {
		wg.Add(1)
		go func(i int, j job) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			r := dockerUpdate{name: j.name, image: j.image}
			defer func() { results[i] = r }()

			ref, ok := parseImageRef(j.image)
			if !ok {
				r.skipped = "runs an image by id, not by name"
				return
			}
			if ref.digest != "" {
				r.skipped = "pinned to a digest"
				return
			}
			var img struct {
				RepoDigests []string `json:"RepoDigests"`
			}
			if err := dockerGetJSON(ctx, docker, "/images/"+url.PathEscape(j.imageID)+"/json", &img); err != nil {
				r.skipped = "image not readable: " + truncate(err.Error(), 80)
				return
			}
			if len(img.RepoDigests) == 0 {
				r.skipped = "built locally, never pulled"
				return
			}

			key := ref.String()
			mu.Lock()
			rd := remote[key]
			if rd == nil {
				rd = &remoteDigest{}
				remote[key] = rd
			}
			mu.Unlock()
			rd.once.Do(func() { rd.digest, rd.err = reg.digest(ctx, ref) })
			if rd.err != nil {
				r.skipped = rd.err.Error()
				return
			}
			r.update = true
			for _, d := range img.RepoDigests {
				if _, dig, ok := strings.Cut(d, "@"); ok && dig == rd.digest {
					r.update = false
				}
			}
		}(i, j)
	}
	wg.Wait()
	return judgeDockerUpdates(results, time.Since(start), c.Options.Bool("alert", false))
}

type remoteDigest struct {
	once   sync.Once
	digest string
	err    error
}

// judgeDockerUpdates writes the message: which containers have an update and
// how many could not be checked.
func judgeDockerUpdates(results []dockerUpdate, latency time.Duration, alert bool) Outcome {
	var updates, skipped []string
	checked := 0
	for _, r := range results {
		switch {
		case r.skipped != "":
			skipped = append(skipped, fmt.Sprintf("%s (%s)", r.name, r.skipped))
		case r.update:
			updates = append(updates, r.name)
			checked++
		default:
			checked++
		}
	}
	sort.Strings(updates)
	sort.Strings(skipped)

	var msg string
	switch {
	case len(updates) == 0:
		msg = fmt.Sprintf("all %d containers are up to date", checked)
		if checked == 1 {
			msg = "the container is up to date"
		}
	case len(updates) == 1:
		msg = fmt.Sprintf("update available: %s", updates[0])
	default:
		msg = fmt.Sprintf("%d updates available: %s", len(updates), strings.Join(updates, ", "))
	}
	if len(skipped) > 0 {
		msg += fmt.Sprintf("; %d not checked: %s", len(skipped), strings.Join(skipped, ", "))
	}
	msg = truncate(msg, 900)
	if checked == 0 && len(skipped) > 0 {
		return Outcome{Success: false, Latency: latency, Message: msg, Err: errors.New("no container could be checked")}
	}
	if alert && len(updates) > 0 {
		return Outcome{Success: false, Latency: latency, StatusCode: len(updates), Message: msg, Err: errors.New("updates available")}
	}
	return Outcome{Success: true, Latency: latency, StatusCode: len(updates), Message: msg}
}

// ---------------------------------------------------------------------------
// Docker socket
// ---------------------------------------------------------------------------

func dockerSocketClient(socket string) *http.Client {
	return &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, "unix", socket)
		},
	}}
}

func dockerGetJSON(ctx context.Context, client *http.Client, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://docker"+path, nil)
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		detail := dockerAPIMessage(body)
		if detail == "" {
			detail = http.StatusText(resp.StatusCode)
		}
		return fmt.Errorf("the Docker API answered %d: %s", resp.StatusCode, detail)
	}
	return json.Unmarshal(body, out)
}

// ---------------------------------------------------------------------------
// image references and the registry
// ---------------------------------------------------------------------------

type imageRef struct {
	registry string // host used for the API, registry-1.docker.io for Docker Hub
	repo     string // library/nginx, linuxserver/nextcloud
	tag      string
	digest   string
}

func (r imageRef) String() string { return r.registry + "/" + r.repo + ":" + r.tag }

var hexID = regexp.MustCompile(`^(sha256:)?[0-9a-f]{12,64}$`)

// parseImageRef splits an image reference the way the Docker CLI does: the
// first part is a registry only when it has a dot or a port or is localhost.
func parseImageRef(s string) (imageRef, bool) {
	s = strings.TrimSpace(s)
	if s == "" || hexID.MatchString(s) {
		return imageRef{}, false
	}
	var r imageRef
	if name, dig, ok := strings.Cut(s, "@"); ok {
		s, r.digest = name, dig
	}
	if i := strings.LastIndex(s, ":"); i > strings.LastIndex(s, "/") {
		s, r.tag = s[:i], s[i+1:]
	}
	if r.tag == "" {
		r.tag = "latest"
	}
	first, rest, hasSlash := strings.Cut(s, "/")
	if hasSlash && (strings.ContainsAny(first, ".:") || first == "localhost") {
		r.registry, r.repo = first, rest
	} else {
		r.registry, r.repo = "docker.io", s
	}
	if r.registry == "docker.io" || r.registry == "index.docker.io" {
		r.registry = "registry-1.docker.io"
		if !strings.Contains(r.repo, "/") {
			r.repo = "library/" + r.repo
		}
	}
	return r, r.repo != ""
}

// newRegistryScheme is the scheme registries are spoken to with; tests set it
// to http for a local fake.
var newRegistryScheme = "https"

type registryClient struct {
	http   *http.Client
	mu     sync.Mutex
	tokens map[string]string // scope → bearer token
	// scheme is replaceable in tests.
	scheme string
}

var manifestAccept = strings.Join([]string{
	"application/vnd.oci.image.index.v1+json",
	"application/vnd.docker.distribution.manifest.list.v2+json",
	"application/vnd.docker.distribution.manifest.v2+json",
	"application/vnd.oci.image.manifest.v1+json",
}, ", ")

// digest asks the registry which manifest the tag points at now.
func (rc *registryClient) digest(ctx context.Context, ref imageRef) (string, error) {
	scheme := rc.scheme
	if scheme == "" {
		scheme = "https"
	}
	u := fmt.Sprintf("%s://%s/v2/%s/manifests/%s", scheme, ref.registry, ref.repo, url.PathEscape(ref.tag))
	for _, method := range []string{http.MethodHead, http.MethodGet} {
		d, err := rc.manifest(ctx, method, u, ref)
		if err != nil || d != "" {
			return d, err
		}
	}
	return "", errors.New("the registry sent no digest")
}

func (rc *registryClient) manifest(ctx context.Context, method, u string, ref imageRef) (string, error) {
	do := func(token string) (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, method, u, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Accept", manifestAccept)
		req.Header.Set("User-Agent", "ProbeGlass")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		return rc.http.Do(req)
	}
	scope := "repository:" + ref.repo + ":pull"
	rc.mu.Lock()
	token := rc.tokens[ref.registry+" "+scope]
	rc.mu.Unlock()

	resp, err := do(token)
	if err != nil {
		return "", fmt.Errorf("registry %s unreachable", ref.registry)
	}
	if resp.StatusCode == http.StatusUnauthorized {
		challenge := resp.Header.Get("WWW-Authenticate")
		resp.Body.Close()
		token, err = rc.anonymousToken(ctx, challenge, scope)
		if err != nil {
			return "", err
		}
		rc.mu.Lock()
		rc.tokens[ref.registry+" "+scope] = token
		rc.mu.Unlock()
		if resp, err = do(token); err != nil {
			return "", fmt.Errorf("registry %s unreachable", ref.registry)
		}
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return "", errors.New("private image, the registry wants a login")
	case resp.StatusCode == http.StatusNotFound:
		return "", errors.New("tag not found in the registry")
	case resp.StatusCode == http.StatusTooManyRequests:
		return "", errors.New("registry rate limit reached")
	case resp.StatusCode != http.StatusOK:
		return "", fmt.Errorf("registry answered %d", resp.StatusCode)
	}
	if d := resp.Header.Get("Docker-Content-Digest"); strings.HasPrefix(d, "sha256:") {
		return d, nil
	}
	if method == http.MethodHead {
		return "", nil
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return "", errors.New("could not read the manifest")
	}
	sum := sha256.Sum256(body)
	return "sha256:" + hex.EncodeToString(sum[:]), nil
}

var challengeParam = regexp.MustCompile(`(\w+)="([^"]*)"`)

// anonymousToken follows a Bearer challenge to the registry's token service,
// without credentials: public images need none.
func (rc *registryClient) anonymousToken(ctx context.Context, challenge, scope string) (string, error) {
	if !strings.HasPrefix(strings.ToLower(challenge), "bearer ") {
		return "", errors.New("private image, the registry wants a login")
	}
	params := map[string]string{}
	for _, m := range challengeParam.FindAllStringSubmatch(challenge, -1) {
		params[strings.ToLower(m[1])] = m[2]
	}
	realm := params["realm"]
	if realm == "" || !(strings.HasPrefix(realm, "https://") || strings.HasPrefix(realm, "http://")) {
		return "", errors.New("the registry's login challenge has no usable realm")
	}
	q := url.Values{}
	if s := params["service"]; s != "" {
		q.Set("service", s)
	}
	if s := params["scope"]; s != "" {
		scope = s
	}
	q.Set("scope", scope)
	sep := "?"
	if strings.Contains(realm, "?") {
		sep = "&"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, realm+sep+q.Encode(), nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "ProbeGlass")
	resp, err := rc.http.Do(req)
	if err != nil {
		return "", errors.New("the registry's token service is unreachable")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", errors.New("private image, the registry wants a login")
	}
	var tok struct {
		Token       string `json:"token"`
		AccessToken string `json:"access_token"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&tok); err != nil {
		return "", errors.New("the registry's token service sent no token")
	}
	if tok.Token != "" {
		return tok.Token, nil
	}
	if tok.AccessToken != "" {
		return tok.AccessToken, nil
	}
	return "", errors.New("the registry's token service sent no token")
}
