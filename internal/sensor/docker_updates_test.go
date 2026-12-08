package sensor

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/j000k3r/probeglass/internal/model"
)

func TestParseImageRef(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"nginx", "registry-1.docker.io/library/nginx:latest"},
		{"nginx:1.27", "registry-1.docker.io/library/nginx:1.27"},
		{"linuxserver/nextcloud:latest", "registry-1.docker.io/linuxserver/nextcloud:latest"},
		{"docker.io/library/redis:7", "registry-1.docker.io/library/redis:7"},
		{"lscr.io/linuxserver/nextcloud", "lscr.io/linuxserver/nextcloud:latest"},
		{"ghcr.io/j000k3r/probeglass:dev", "ghcr.io/j000k3r/probeglass:dev"},
		{"localhost:5000/app:v2", "localhost:5000/app:v2"},
	} {
		r, ok := parseImageRef(tc.in)
		if !ok || r.String() != tc.want {
			t.Errorf("%q → %q (%v), want %q", tc.in, r.String(), ok, tc.want)
		}
	}
	if _, ok := parseImageRef("sha256:0123456789abcdef0123"); ok {
		t.Error("an image id parsed as a reference")
	}
	if r, _ := parseImageRef("nginx@sha256:abc"); r.digest != "sha256:abc" {
		t.Errorf("digest = %q", r.digest)
	}
}

// fakeRegistry serves two tags behind an anonymous Bearer challenge.
func fakeRegistry(t *testing.T) string {
	t.Helper()
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/token":
			if !strings.Contains(r.URL.Query().Get("scope"), ":pull") {
				http.Error(w, "bad scope", 400)
				return
			}
			fmt.Fprint(w, `{"token":"anon"}`)
		case r.Header.Get("Authorization") != "Bearer anon":
			w.Header().Set("WWW-Authenticate", fmt.Sprintf(`Bearer realm="%s/token",service="fake"`, srv.URL))
			w.WriteHeader(401)
		case r.URL.Path == "/v2/team/app/manifests/latest":
			w.Header().Set("Docker-Content-Digest", "sha256:new")
		case r.URL.Path == "/v2/team/app/manifests/sha256:new":
			fmt.Fprint(w, `{"manifests":[{"digest":"sha256:arm","platform":{"os":"linux","architecture":"arm64"}},
				{"digest":"sha256:amd","platform":{"os":"linux","architecture":"amd64"}}]}`)
		case r.URL.Path == "/v2/team/app/manifests/sha256:amd":
			fmt.Fprint(w, `{"config":{"digest":"sha256:cfg"}}`)
		case r.URL.Path == "/v2/team/app/blobs/sha256:cfg":
			fmt.Fprint(w, `{"config":{"Labels":{"org.opencontainers.image.version":"2.0.0"}}}`)
		case r.URL.Path == "/v2/team/db/manifests/16":
			w.Header().Set("Docker-Content-Digest", "sha256:same")
		case r.URL.Path == "/v2/team/secret/manifests/latest":
			w.WriteHeader(403)
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(srv.Close)
	return strings.TrimPrefix(srv.URL, "http://")
}

func TestDockerUpdatesFindsNewerImages(t *testing.T) {
	reg := fakeRegistry(t)
	socket := dockerStub(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/containers/json":
			fmt.Fprintf(w, `[
				{"Names":["/app"],"Image":"%[1]s/team/app","ImageID":"sha256:a"},
				{"Names":["/db"],"Image":"%[1]s/team/db:16","ImageID":"sha256:b"},
				{"Names":["/secret"],"Image":"%[1]s/team/secret","ImageID":"sha256:c"},
				{"Names":["/built"],"Image":"mytool","ImageID":"sha256:d"},
				{"Names":["/skipme"],"Image":"%[1]s/team/app","ImageID":"sha256:a"}
			]`, reg)
		case "/images/sha256:a/json":
			fmt.Fprint(w, `{"RepoDigests":["x/team/app@sha256:old"],"Os":"linux","Architecture":"amd64",
				"Config":{"Labels":{"org.opencontainers.image.version":"1.9.0"}}}`)
		case "/images/sha256:b/json":
			fmt.Fprint(w, `{"RepoDigests":["x/team/db@sha256:same"]}`)
		case "/images/sha256:c/json":
			fmt.Fprint(w, `{"RepoDigests":["x/team/secret@sha256:z"]}`)
		case "/images/sha256:d/json":
			fmt.Fprint(w, `{"RepoDigests":[]}`)
		default:
			http.NotFound(w, r)
		}
	}))

	// The fake registry speaks plain HTTP; swap the scheme through a wrapper.
	old := newRegistryScheme
	newRegistryScheme = "http"
	defer func() { newRegistryScheme = old }()

	c := model.Sensor{Type: model.SensorDockerUpdates, Target: "*", Interval: 3600, Timeout: 30,
		Options: model.Options{"socket": socket, "ignore": "skipme"}}
	out := DockerUpdatesProber{}.Run(context.Background(), c)
	if !out.Success || out.StatusCode != 1 {
		t.Fatalf("got %v %d %q", out.Success, out.StatusCode, out.Message)
	}
	for _, want := range []string{
		"update available: app",
		"2 not checked: built (built locally, never pulled), secret (private image, the registry wants a login)",
	} {
		if !strings.Contains(out.Message, want) {
			t.Errorf("message %q lacks %q", out.Message, want)
		}
	}

	if out.Containers == nil || len(out.Containers.Containers) != 4 {
		t.Fatalf("report = %+v", out.Containers)
	}
	app := out.Containers.Containers[0]
	if app.Name != "app" || app.Status != model.ContainerUpdate || app.Current != "1.9.0" ||
		app.Available != "2.0.0" || app.CurrentDigest != "sha256:old" || app.AvailableDigest != "sha256:new" {
		t.Errorf("app = %+v", app)
	}
	if last := out.Containers.Containers[3]; last.Name != "db" || last.Status != model.ContainerCurrent {
		t.Errorf("the up-to-date container is not last: %+v", last)
	}

	c.Options["alert"] = true
	if out := (DockerUpdatesProber{}).Run(context.Background(), c); out.Success {
		t.Errorf("alert mode still succeeded: %q", out.Message)
	}

	c.Target = "db"
	if out := (DockerUpdatesProber{}).Run(context.Background(), c); !out.Success || out.Message != "the container is up to date" {
		t.Errorf("db: %v %q", out.Success, out.Message)
	}
	c.Target = "gone"
	if out := (DockerUpdatesProber{}).Run(context.Background(), c); out.Success {
		t.Error("a missing container passed")
	}
}

func TestImageVersion(t *testing.T) {
	for labels, want := range map[string]string{
		"build_version=Linuxserver.io version:- 31.0.2-ls12 Build-date:- 2026-12-01": "31.0.2-ls12",
		"org.opencontainers.image.version=1.4.2":                                     "1.4.2",
		"maintainer=someone":                                                         "",
	} {
		k, v, _ := strings.Cut(labels, "=")
		if got := imageVersion(map[string]string{k: v}); got != want {
			t.Errorf("%s: got %q, want %q", labels, got, want)
		}
	}
}

func TestDockerUpdatesValidate(t *testing.T) {
	p := DockerUpdatesProber{}
	if err := p.Validate(model.Sensor{Target: "*", Interval: 21600}); err != nil {
		t.Errorf("valid sensor rejected: %v", err)
	}
	if p.Validate(model.Sensor{Target: "*", Interval: 60}) == nil {
		t.Error("a one-minute interval was accepted")
	}
}
