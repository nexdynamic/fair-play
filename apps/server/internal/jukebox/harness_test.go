package jukebox

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/nexdynamic/fair-play/internal/access"
	"github.com/nexdynamic/fair-play/internal/devmock"
	"github.com/nexdynamic/fair-play/internal/settings"
	"github.com/pocketbase/pocketbase/apis"
	"github.com/pocketbase/pocketbase/core"
	_ "github.com/pocketbase/pocketbase/migrations"
)

// officeZone is the clock the tests' instance keeps.
var officeZone = func() *time.Location {
	zone, err := time.LoadLocation("Europe/London")
	if err != nil {
		panic(err)
	}
	return zone
}()

// Tests read no deployment files or environment for migration 3; its own
// tests set what they need.
func init() {
	ReadLegacyInputs = func() (LegacyInputs, error) { return LegacyInputs{}, nil }
}

// personal makes services personal accounts, as an administrator would.
func (h *harness) personal(services ...string) {
	h.t.Helper()
	for _, service := range services {
		if err := h.server.Providers.Set(settings.ServiceKey(service, "account"), settings.AccountPersonal, ""); err != nil {
			h.t.Fatal(err)
		}
	}
}

// harness is an in-process Fair Play (no live Volumio transport) on a fresh
// PocketBase in a temporary directory, with the mock Google sign-in.
type harness struct {
	t      *testing.T
	app    core.App
	server *Server
	http   *httptest.Server
	google *httptest.Server
}

func newHarness(t *testing.T, configure ...func(*Config)) *harness {
	t.Helper()
	return newHarnessWith(t, nil, configure...)
}

// newHarnessWith runs prepare on the server before its routes are added.
func newHarnessWith(t *testing.T, prepare func(*Server), configure ...func(*Config)) *harness {
	t.Helper()
	google := httptest.NewServer(devmock.GoogleHandler())
	t.Cleanup(google.Close)
	cfg := Config{
		Root: t.TempDir(), DataDir: t.TempDir(), Volumio: "http://127.0.0.1:1", StaticRoot: t.TempDir(),
		ArtExtraHosts: map[string]bool{}, DisabledServices: map[string]bool{},
		Google: GoogleConfig{ClientID: "client", ClientSecret: "secret", Domain: "example.com",
			AuthURL: google.URL + "/auth", TokenURL: google.URL + "/token", UserInfoURL: google.URL + "/userinfo"},
		Now: func() time.Time { return time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC) },
		// Tests run on one clock whatever the machine's zone.
		Getenv: func(key string) (string, bool) {
			if key == "FAIRPLAY_INSTANCE_TIMEZONE" {
				return officeZone.String(), true
			}
			return "", false
		},
	}
	for _, f := range configure {
		f(&cfg)
	}
	// The fakes need no pacing; the clients still keep their order.
	cfg.ListenBrainz.Wait, cfg.Discogs.Wait = noWait, noWait
	app := core.NewBaseApp(core.BaseAppConfig{DataDir: cfg.DataDir})
	if err := app.Bootstrap(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = app.ResetBootstrapState() })
	if err := Prepare(app, cfg.Google); err != nil {
		t.Fatal(err)
	}
	s, err := New(cfg, app)
	if err != nil {
		t.Fatal(err)
	}
	s.BindSignIn(app)
	if prepare != nil {
		prepare(s)
	}
	router, err := apis.NewRouter(app)
	if err != nil {
		t.Fatal(err)
	}
	s.Routes(&core.ServeEvent{App: app, Router: router})
	mux, err := router.BuildMux()
	if err != nil {
		t.Fatal(err)
	}
	h := &harness{t: t, app: app, server: s, http: httptest.NewServer(mux), google: google}
	t.Cleanup(func() {
		h.http.Close()
		s.Plays.Flush() // Its timer must not outlive the database.
	})
	return h
}

type response struct {
	Status int
	Body   M
	Header http.Header
}

func (h *harness) do(method, path, token string, body any, header ...string) response {
	h.t.Helper()
	var reader io.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		reader = bytes.NewReader(raw)
	}
	req, _ := http.NewRequest(method, h.http.URL+path, reader)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", token)
	}
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	out := response{Status: resp.StatusCode, Header: resp.Header}
	_ = json.Unmarshal(raw, &out.Body)
	return out
}

func (h *harness) post(path, token string, body any) response {
	h.t.Helper()
	return h.do(http.MethodPost, path, token, body)
}

func (h *harness) get(path, token string) response {
	h.t.Helper()
	return h.do(http.MethodGet, path, token, nil)
}

// join makes a guest and returns its token.
func (h *harness) join(name string) (string, M) {
	h.t.Helper()
	r := h.post("/api/join", "", M{"name": name})
	if r.Status != 200 {
		h.t.Fatalf("join %q: %d %v", name, r.Status, r.Body)
	}
	return Str(r.Body, "token"), r.Body
}

// signIn runs PocketBase's Google OAuth2 flow against the mock, as the browser does.
func (h *harness) signIn(token, account string) response {
	h.t.Helper()
	start := h.post("/api/sign-in", token, M{})
	provider := start.Body
	redirect := Str(provider, "redirectURL")
	authURL, err := url.Parse(Str(provider, "url"))
	if err != nil || start.Status != http.StatusOK || authURL.Query().Get("redirect_uri") != redirect ||
		authURL.Query().Get("code_challenge") == "" || authURL.Query().Get("state") != Str(provider, "state") {
		h.t.Fatalf("invalid sign-in start: %+v", start)
	}
	choose := h.google.URL + "/choose?" + url.Values{"account": {account}, "redirect_uri": {redirect},
		"state": {Str(provider, "state")}}.Encode()
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Get(choose)
	if err != nil {
		h.t.Fatal(err)
	}
	resp.Body.Close()
	location, _ := url.Parse(resp.Header.Get("Location"))
	return h.post("/api/collections/people/auth-with-oauth2", token, M{"provider": "google",
		"code": location.Query().Get("code"), "codeVerifier": Str(provider, "codeVerifier"), "redirectURL": redirect})
}

var track = M{"uri": "tidal://song/1", "service": "tidal", "title": "Song One", "artist": "Artist", "album": "Album", "duration": 200.0}

func trackN(n int) M {
	return With(track, "uri", "tidal://song/"+string(rune('0'+n)), "title", "Song "+string(rune('0'+n)))
}

func noWait(ctx context.Context, _ time.Duration) error { return ctx.Err() }

// developer is a member's token for the developer tools and diagnostics.
func (h *harness) developer() string {
	h.t.Helper()
	return h.member("Developer")
}

// member joins and makes the person a member.
func (h *harness) member(name string) string {
	h.t.Helper()
	token, profile := h.join(name)
	person, err := h.app.FindRecordById(People, Str(profile, "id"))
	if err != nil {
		h.t.Fatal(err)
	}
	person.Set(access.RoleField, string(access.Member))
	person.Set("guest", false)
	if err := h.app.Save(person); err != nil {
		h.t.Fatal(err)
	}
	return token
}
