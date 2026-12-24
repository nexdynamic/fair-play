package jukebox

// Music services as providers: what this build supports, what the player
// has installed, what an administrator configured and switched on, whether
// it is signed in, and whether it can be used right now. See
// docs/generalisation/providers.md.
//
// A provider's state is a ladder; each rung needs the ones before it:
//
//	supported     this build knows the service (always true here)
//	installed     the player has the plugin and it is active (Volumio's music
//	              sources list); "unknown" until the player answers
//	configured    the catalogue and metadata services need settings first;
//	              Volumio services need nothing beyond the plugin
//	authenticated the service accepted us; "unknown" until it does
//	enabled       an administrator has it on (services.<id>.enabled)
//	available     usable now: all of the above, and for a personal account,
//	              switched on today
//
// Unknown never hides a service: an unreachable player must not empty the
// search page. Only a player that answers without the plugin does.

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/nexdynamic/fair-play/internal/access"
	"github.com/nexdynamic/fair-play/internal/providers/nativeradio"
	"github.com/nexdynamic/fair-play/internal/settings"
	"github.com/pocketbase/dbx"
	"github.com/pocketbase/pocketbase/core"
)

// Provider kinds.
const (
	ProviderStream    = "stream"    // played through a Volumio plugin
	ProviderCatalogue = "catalogue" // recordings streamed from their own server
	ProviderMetadata  = "metadata"  // genres and recording matches
)

// Tri-state answers.
const (
	Yes     = "yes"
	No      = "no"
	Unknown = "unknown"
)

// Capabilities a provider may have.
const (
	CapSearch      = "search"
	CapBrowse      = "browse"
	CapPlaylists   = "playlists"
	CapMixes       = "mixes"
	CapRadio       = "radio"       // the player continues with its own radio
	CapNativeRadio = "nativeRadio" // radio through a host daemon (host capability)
	CapPersonal    = "personal"    // can be one person's own account
	CapMatching    = "matching"    // library tracks can be matched on it
	CapRecordings  = "recordings"
	CapShareLinks  = "shareLinks"
	CapGenres      = "genres"
	CapRecordingID = "recordingIds"
)

// StreamService is a music service played through a Volumio plugin.
type StreamService struct {
	ID       string
	Name     string
	Plugin   string   // the plugin that searches it
	Prefixes []string // its URIs in Volumio browse lists
	Caps     []string
}

// StreamServices are the Volumio services this build supports.
var StreamServices = []StreamService{
	{ID: "tidal", Name: "Tidal", Plugin: "tidal", Prefixes: []string{"tidal://"},
		Caps: []string{CapSearch, CapBrowse, CapPlaylists, CapMixes, CapPersonal, CapMatching}},
	{ID: "spotify", Name: "Spotify", Plugin: "spop", Prefixes: []string{"spotify:", "spotify/", "spop/"},
		Caps: []string{CapSearch, CapBrowse, CapPlaylists, CapNativeRadio, CapPersonal, CapMatching}},
	{ID: "ytmusic", Name: "YouTube Music", Plugin: "ytmusic", Prefixes: []string{"ytmusic/"},
		Caps: []string{CapSearch, CapBrowse, CapPlaylists, CapRadio, CapPersonal, CapMatching}},
	{ID: "soundcloud", Name: "SoundCloud", Plugin: "soundcloud", Prefixes: []string{"soundcloud/"},
		Caps: []string{CapSearch, CapBrowse, CapPlaylists, CapPersonal, CapMatching}},
}

func streamService(id string) (StreamService, bool) {
	for _, svc := range StreamServices {
		if svc.ID == id {
			return svc, true
		}
	}
	return StreamService{}, false
}

// ProviderStatus is one provider as an administrator sees it.
type ProviderStatus struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	Kind          string   `json:"kind"`
	Icon          string   `json:"icon,omitempty"`
	Capabilities  []string `json:"capabilities"`
	Supported     bool     `json:"supported"`
	Installed     string   `json:"installed"`
	Configured    bool     `json:"configured"`
	Authenticated string   `json:"authenticated"`
	Enabled       bool     `json:"enabled"`
	Available     bool     `json:"available"`
	// Reason names the first rung missing: off, not_installed,
	// not_configured, unauthenticated, account_off, unreachable, no_owner.
	Reason string `json:"reason,omitempty"`
	// Locked lists settings the server's environment enforces.
	Locked []string `json:"locked,omitempty"`
	// Stream services: shared or personal, who may claim, and the owner.
	Account string `json:"account,omitempty"`
	Claim   string `json:"claim,omitempty"`
	OwnerID string `json:"ownerId,omitempty"`
	Owner   string `json:"owner,omitempty"`
	// Metadata services and the catalogue.
	Status *ServiceActivity `json:"status,omitempty"`
}

// ServiceActivity is what a service has been doing: never a credential.
type ServiceActivity struct {
	State     string  `json:"state"` // idle, working, cooling, failing, off
	LastOK    float64 `json:"lastOk,omitempty"`
	LastError string  `json:"lastError,omitempty"`
	ErrorAt   float64 `json:"errorAt,omitempty"`
	// Quota is when a rate-limited service may be asked again.
	CoolingUntil float64 `json:"coolingUntil,omitempty"`
	Detail       M       `json:"detail,omitempty"`
}

// PublicService is a provider as every browser sees it: enough to show it,
// brand it and hide what it can't do. Nothing private.
type PublicService struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Kind         string   `json:"kind"`
	Icon         string   `json:"icon,omitempty"`
	Capabilities []string `json:"capabilities"`
	Available    bool     `json:"available"`
	Personal     bool     `json:"personal,omitempty"`
	// LongSeconds is the catalogue's long-recording threshold.
	LongSeconds float64 `json:"longSeconds,omitempty"`
}

// providerState is everything the provider layer keeps while running.
type providerState struct {
	mu        sync.RWMutex
	plugins   map[string]bool // active Volumio music-source plugins, by service id
	checked   time.Time       // when the player last answered the sources list
	checkErr  string
	observed  map[string]bool // services seen answering a search: installed and signed in
	host      HostCapabilities
	catalogue *catalogueRuntime
	activity  map[string]*ServiceActivity
	published string // the last public services sent, to skip repeats
	settling  sourceSettling
}

func newProviderState() *providerState {
	return &providerState{observed: map[string]bool{}, activity: map[string]*ServiceActivity{}, settling: newSourceSettling()}
}

// openProviders opens the provider settings: env FAIRPLAY_* first, then the
// variables older deployments used (settings.LegacyEnv), then stored values.
func openProviders(cfg Config, app core.App) (*settings.Store, error) {
	getenv := cfg.Getenv
	if getenv == nil {
		getenv = os.LookupEnv
	}
	return settings.Open(app, settings.Providers(), settings.Options{Now: cfg.Now, Getenv: settings.LegacyEnv(getenv)})
}

// serviceSetting reads a per-service setting.
func (s *Server) serviceSetting(service, field string) string {
	if s.Providers == nil {
		return map[string]string{"account": settings.AccountShared, "claim": settings.ClaimAnyone}[field]
	}
	return s.Providers.String(settings.ServiceKey(service, field))
}

// serviceOn reports a stream service an administrator has on and the
// deployment hasn't switched off.
func (s *Server) serviceOn(service string) bool {
	if s.Cfg.DisabledServices[service] {
		return false
	}
	return s.Providers == nil || s.Providers.Bool(settings.ServiceKey(service, "enabled"))
}

// installed is whether the player has the service's plugin: yes, no or unknown.
func (s *Server) installed(service string) string {
	p := s.prov
	p.mu.RLock()
	defer p.mu.RUnlock()
	switch {
	case p.observed[service]:
		return Yes
	case p.checked.IsZero() || p.plugins == nil:
		return Unknown
	case p.plugins[service]:
		return Yes
	}
	return No
}

// streamUsable is a stream service that may be used, accounts aside.
func (s *Server) streamUsable(service string) bool {
	return s.serviceOn(service) && s.installed(service) != No
}

// personalSource reports a source that is somebody's own account.
func (s *Server) personalSource(source string) bool {
	if _, ok := streamService(source); !ok {
		return false
	}
	return s.serviceSetting(source, "account") == settings.AccountPersonal
}

// personalSources are the services set up as personal accounts, usable or not.
func (s *Server) personalSources() []string {
	var out []string
	for _, svc := range StreamServices {
		if s.personalSource(svc.ID) && s.streamUsable(svc.ID) {
			out = append(out, svc.ID)
		}
	}
	return out
}

// ---- Detecting the player's plugins ----

// pluginRecheck is how often the player's music sources are listed again.
const pluginRecheck = 5 * time.Minute

// detectPlugins lists the player's active music sources. Volumio answers its
// REST browse without a URI with them; a source counts by its plugin name or
// its URI. A player that doesn't answer leaves what was known.
func (s *Server) detectPlugins() error {
	data, err := s.FetchVolumio("browse", nil, 0)
	if err != nil {
		s.prov.mu.Lock()
		s.prov.checkErr = "The player didn't list its music sources."
		s.prov.mu.Unlock()
		return err
	}
	found := map[string]bool{}
	var visit func(items []any)
	visit = func(items []any) {
		for _, raw := range items {
			item, ok := raw.(M)
			if !ok {
				continue
			}
			if nested := List(item, "items"); len(nested) > 0 {
				visit(nested)
			}
			plugin, uri := Str(item, "plugin_name"), Str(item, "uri")
			for _, svc := range StreamServices {
				if plugin == svc.Plugin || plugin == svc.ID {
					found[svc.ID] = true
				}
				for _, prefix := range svc.Prefixes {
					if uri != "" && (strings.HasPrefix(uri, prefix) || uri == strings.TrimRight(prefix, ":/")) {
						found[svc.ID] = true
					}
				}
			}
		}
	}
	visit(List(Obj(data, "navigation"), "lists"))
	s.prov.mu.Lock()
	s.prov.settleLocked(found)
	s.prov.checked, s.prov.checkErr = s.Cfg.Now(), ""
	s.prov.mu.Unlock()
	return nil
}

// observeService records a service answering: its plugin is there and it
// accepted us, whatever the sources list said.
func (s *Server) observeService(service string) {
	service = ServiceKey(service)
	s.prov.mu.Lock()
	seen := s.prov.observed[service]
	s.prov.observed[service] = true
	delete(s.prov.settling.awaited, service)
	delete(s.prov.settling.lost, service)
	s.prov.mu.Unlock()
	if !seen {
		s.servicesChanged()
	}
}

// watchPlugins rechecks the player's sources, publishing a change: now and
// then, and often while one is expected back.
func (s *Server) watchPlugins(ctx context.Context) {
	last := ""
	for {
		if err := s.detectPlugins(); err == nil {
			if now := strings.Join(s.EnabledSources(nil), ",") + ";" + strings.Join(s.lostSources(), ","); now != last {
				last = now
				s.servicesChanged()
				s.PublishQueue()
				s.Engine.offer("queue", nil) // Requests may be able to play now.
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-s.prov.settling.kick:
		case <-time.After(s.prov.recheckAfter()):
		}
	}
}

// ---- Status ----

func (s *Server) lockedKeys(keys ...string) []string {
	var out []string
	if s.Providers == nil {
		return nil
	}
	for _, entry := range s.Providers.Describe() {
		if entry.Locked && slices.Contains(keys, entry.Key) {
			out = append(out, entry.Key)
		}
	}
	return out
}

// streamStatus is a Volumio service's ladder.
func (s *Server) streamStatus(svc StreamService, rows map[string]accountRow, enabled map[string]bool, names M) ProviderStatus {
	caps := slices.Clone(svc.Caps)
	if cap := nativeradio.CapabilityFor(svc.Plugin); !cap.Supported {
		caps = slices.DeleteFunc(caps, func(c string) bool { return c == CapRadio })
	}
	if !s.prov.host.SpotifyRadio {
		caps = slices.DeleteFunc(caps, func(c string) bool { return c == CapNativeRadio })
	}
	st := ProviderStatus{ID: svc.ID, Name: svc.Name, Kind: ProviderStream, Capabilities: caps, Supported: true,
		Installed: s.installed(svc.ID), Configured: true, Enabled: s.serviceOn(svc.ID),
		Account: s.serviceSetting(svc.ID, "account"), Claim: s.serviceSetting(svc.ID, "claim"),
		Locked: s.lockedKeys(settings.ServiceKey(svc.ID, "enabled"), settings.ServiceKey(svc.ID, "account"), settings.ServiceKey(svc.ID, "claim"))}
	if s.Cfg.DisabledServices[svc.ID] && !slices.Contains(st.Locked, settings.ServiceKey(svc.ID, "enabled")) {
		st.Locked = append(st.Locked, settings.ServiceKey(svc.ID, "enabled"))
	}
	s.prov.mu.RLock()
	st.Authenticated = Unknown
	if s.prov.observed[svc.ID] {
		st.Authenticated = Yes
	}
	s.prov.mu.RUnlock()
	if st.Account == settings.AccountPersonal {
		st.OwnerID = rows[svc.ID].Owner
		if person, ok := names[st.OwnerID].(M); ok {
			st.Owner = Str(person, "name")
		}
	}
	st.Available = enabled[svc.ID]
	switch {
	case !st.Enabled:
		st.Reason = "off"
	case st.Installed == No:
		st.Reason = "not_installed"
	case st.Account == settings.AccountPersonal && st.OwnerID == "":
		st.Reason = "no_owner"
	case !st.Available:
		st.Reason = "account_off"
	}
	return st
}

// ProviderStatuses lists every provider: the Volumio services, the custom
// catalogue and the metadata services.
func (s *Server) ProviderStatuses() ([]ProviderStatus, error) {
	rows, err := s.accountRows()
	if err != nil {
		return nil, err
	}
	owners := []string{}
	for _, row := range rows {
		owners = append(owners, row.Owner)
	}
	names, err := s.Who(owners)
	if err != nil {
		return nil, err
	}
	enabled := enabledSet(s.EnabledSources(nil))
	out := []ProviderStatus{}
	for _, svc := range StreamServices {
		out = append(out, s.streamStatus(svc, rows, enabled, names))
	}
	if st, ok := s.catalogueStatus(); ok {
		out = append(out, st)
	}
	out = append(out, s.metadataStatuses()...)
	return out, nil
}

// PublicServices are the services browsers may show, available or not, with
// their branding. A service switched off or missing from the player isn't
// listed at all.
func (s *Server) PublicServices() []PublicService {
	enabled := enabledSet(s.EnabledSources(nil))
	out := []PublicService{}
	for _, svc := range StreamServices {
		if !s.streamUsable(svc.ID) {
			continue
		}
		caps := slices.Clone(svc.Caps)
		if !s.prov.host.SpotifyRadio {
			caps = slices.DeleteFunc(caps, func(c string) bool { return c == CapNativeRadio })
		}
		out = append(out, PublicService{ID: svc.ID, Name: svc.Name, Kind: ProviderStream, Capabilities: caps,
			Available: enabled[svc.ID], Personal: s.personalSource(svc.ID)})
	}
	if c := s.catalogue(); c != nil && c.usable() {
		cfg := c.config()
		out = append(out, PublicService{ID: cfg.Service, Name: cfg.Name, Kind: ProviderCatalogue, Icon: cfg.Icon,
			Capabilities: []string{CapRecordings, CapShareLinks}, Available: enabled[cfg.Service], LongSeconds: s.mergeLongSeconds})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Kind == ProviderStream && out[j].Kind != ProviderStream })
	return out
}

// servicesChanged publishes the public services and wakes what depends on
// which sources are on.
func (s *Server) servicesChanged() {
	if s.Events == nil {
		return
	}
	services := s.PublicServices()
	key := ""
	for _, svc := range services {
		key += svc.ID + ":" + svc.Name + ":" + svc.Icon + ":" + strings.Join(svc.Capabilities, ",") + ":" + boolText(svc.Available) + ";"
	}
	s.prov.mu.Lock()
	same := key == s.prov.published
	s.prov.published = key
	s.prov.mu.Unlock()
	if same {
		return
	}
	s.Events.Update(M{"services": services})
	if s.Engine != nil {
		s.PublishQueue()
	}
}

func boolText(b bool) string {
	if b {
		return "1"
	}
	return "0"
}

// providerSettingsChanged follows an administrator's change to a provider setting.
func (s *Server) providerSettingsChanged(settings.Snapshot) {
	if c := s.catalogue(); c != nil {
		c.reconfigure()
	}
	s.servicesChanged()
	s.wakeLinking()
	s.wakeEnrichment()
	s.publishLibrarySoon()
}

// ---- Accounts by person id ----

// assignOwner gives a personal account to a person (by id), or to nobody,
// which also switches it off. It is the administrators' path
// (accounts.manage); people claim their own through ClaimMusicAccount.
func (s *Server) assignOwner(source, personID string) error {
	if s.Cfg.ReadOnly || !s.personalSource(source) {
		return userErr("Choose a personal music account.")
	}
	if personID != "" {
		person, err := s.App.FindRecordById(People, personID)
		if err != nil || person.GetString(access.StatusField) != access.Active {
			return userErr("Choose a person.")
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.App.RunInTransaction(func(tx core.App) error {
		record, err := tx.FindFirstRecordByFilter(SourceAccess, "source = {:source}", dbx.Params{"source": source})
		if errors.Is(err, sql.ErrNoRows) {
			collection, cerr := tx.FindCollectionByNameOrId(SourceAccess)
			if cerr != nil {
				return cerr
			}
			record = core.NewRecord(collection)
			record.Set("source", source)
		} else if err != nil {
			return err
		}
		if record.GetString("owner") != personID {
			record.Set("owner", personID)
			record.Set("enabled", false)
			record.Set("changedAt", s.Wall())
		}
		return tx.Save(record)
	})
}

// forgetOwner releases the accounts of a person who has been deleted.
func (s *Server) forgetOwner(tx core.App, personID string) error {
	records, err := tx.FindRecordsByFilter(SourceAccess, "owner = {:owner}", "", 0, 0, dbx.Params{"owner": personID})
	if err != nil {
		return err
	}
	for _, record := range records {
		record.Set("owner", "")
		record.Set("enabled", false)
		if err := tx.Save(record); err != nil {
			return err
		}
	}
	return nil
}

// bindProviderHooks keeps ownership pointing at people who exist.
func (s *Server) bindProviderHooks() {
	s.App.OnRecordAfterDeleteSuccess(People).BindFunc(func(e *core.RecordEvent) error {
		if err := s.forgetOwner(e.App, e.Record.Id); err != nil {
			e.App.Logger().Warn("music accounts", "error", err.Error())
		}
		return e.Next()
	})
}
