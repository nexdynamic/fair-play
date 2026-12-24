package jukebox

// A person's data export (docs/generalisation/hardening.md §17): everything
// Fair Play holds that names them, as one JSON document. People export their
// own; administrators with data.manage export anyone's, removed people
// included (they appear as RemovedName, with what history kept).

import (
	"net/http"
	"time"

	"github.com/nexdynamic/fair-play/internal/access"
	"github.com/pocketbase/dbx"
	"github.com/pocketbase/pocketbase/core"
)

// exportVersion changes when the document's shape does.
const exportVersion = 1

// personData lists, per collection, the fields that name a person and the
// fields never exported (secrets and other people's tokens).
var personData = []struct {
	name   string
	fields []string
	omit   []string
}{
	{Requests, []string{"person"}, nil},
	{Turns, []string{"person"}, nil},
	{"track_downvotes", []string{"person"}, nil},
	{"track_likes", []string{"person"}, nil},
	{Plays, []string{"person", "vibeBy", "endedBy"}, nil},
	{PlayEvents, []string{"person"}, nil},
	{SavedVibes, []string{"person"}, nil},
	{"library_tracks", []string{"addedBy"}, nil},
	{"library_collections", []string{"createdBy"}, nil},
	{"genres", []string{"createdBy"}, nil},
	{SourceAccess, []string{"owner"}, nil},
	{Invitations, []string{"createdBy"}, []string{"tokenHash"}},
	{InvitationUses, []string{"person"}, nil},
}

// PersonExport is everything held about one person.
func (s *Server) PersonExport(id string) (M, error) {
	person, err := s.App.FindRecordById(People, id)
	if err != nil {
		return nil, &PlayerError{Msg: "Nobody has that id.", Status: http.StatusNotFound, Code: "not_found"}
	}
	profile := M{
		"id": person.Id, "name": person.GetString("name"), "fullName": person.GetString("fullName"),
		"email": person.Email(), "verified": person.Verified(), "picture": person.GetString("picture"),
		"guest": person.GetBool("guest"), "role": string(access.RoleOf(person)), "status": person.GetString(access.StatusField),
		"created": person.GetDateTime("created").String(),
	}
	var links []*core.ExternalAuth
	if links, err = s.App.FindAllExternalAuthsByRecord(person); err != nil {
		return nil, err
	}
	providers := make([]string, 0, len(links))
	for _, link := range links {
		providers = append(providers, link.Provider())
	}
	profile["signIn"] = providers
	data := M{}
	for _, spec := range personData {
		var where []dbx.Expression
		for _, field := range spec.fields {
			where = append(where, dbx.HashExp{field: id})
		}
		var records []*core.Record
		if err := s.App.RecordQuery(spec.name).Where(dbx.Or(where...)).OrderBy("id").All(&records); err != nil {
			return nil, err
		}
		rows := make([]M, 0, len(records))
		for _, record := range records {
			row := M(record.FieldsData())
			for _, field := range spec.omit {
				delete(row, field)
			}
			rows = append(rows, row)
		}
		data[spec.name] = rows
	}
	return M{"version": exportVersion, "exportedAt": s.Cfg.Now().UTC().Format(time.RFC3339), "person": profile, "data": data}, nil
}

func (s *Server) sendExport(e *core.RequestEvent, id string) error {
	export, err := s.PersonExport(id)
	if err != nil {
		return s.replyError(e, err, "Fair Play couldn't export that. It has been logged; try again.")
	}
	e.Response.Header().Set("Content-Disposition", `attachment; filename="fair-play-`+id+`.json"`)
	return reply(e, http.StatusOK, export)
}

// myExport answers GET /api/me/export.
func (s *Server) myExport(e *core.RequestEvent) error {
	actor := s.Actor(e)
	if actor.Person == nil {
		return s.replyError(e, errJoinFirst, "")
	}
	return s.sendExport(e, actor.Person.Id)
}

// personExport answers GET /api/admin/people/export?id=.
func (s *Server) personExport(e *core.RequestEvent) error {
	id := e.Request.URL.Query().Get("id")
	if id == "" || len(id) > 24 {
		return s.replyError(e, userErr("Choose a person."), "")
	}
	s.App.Logger().Info("data export", "person", id, "by", s.Actor(e).Person.Id)
	return s.sendExport(e, id)
}

// runRetentionNow answers POST /api/admin/data/retention.
func (s *Server) runRetentionNow(*core.RequestEvent, M) (any, error) {
	return s.ApplyRetention()
}
