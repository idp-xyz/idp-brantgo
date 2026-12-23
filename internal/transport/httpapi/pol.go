package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"

	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	"go.idp.xyz/idp-brant/internal/foundation/strictjson"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// POL is what the transport needs from POL.
type POL interface {
	polapi.Commands
	polapi.Queries
	polapi.ListQueries
	polapi.NumberingQueries
	polapi.Reconciler
	polapi.Auditor
}

type configRefJSON struct {
	Kind     string `json:"kind"`
	ID       string `json:"id"`
	Revision int64  `json:"revision"`
}

func (r configRefJSON) api() polapi.ConfigRef {
	return polapi.ConfigRef{Kind: r.Kind, ConfigID: r.ID, Revision: r.Revision}
}

// configDataTypes are the data structures of the configuration kinds POL defines, for the OpenAPI
// document.
func configDataTypes() map[string]reflect.Type {
	out := map[string]reflect.Type{}
	for f := range reflect.TypeFor[polapi.ConfigData]().Fields() {
		out[kindOf(f.Name)] = taggedType(f.Type.Elem())
	}
	return out
}

// configData decodes data as the closed structure of kind. A kind POL does not define is passed
// on with empty data, so POL answers it with its own verdict.
func configData(kind string, data json.RawMessage) (polapi.ConfigData, error) {
	var d polapi.ConfigData
	if len(data) == 0 || data[0] != '{' {
		return d, schemaError{kernel.Reject(kernel.CodeSchemaInvalid, "/args/data", "required object")}
	}
	field, ok := configDataField(kind)
	if !ok {
		return d, nil
	}
	tagged := reflect.New(taggedType(field.Type.Elem()))
	if err := strictjson.Unmarshal(data, tagged.Interface(), strictjson.Limits{MaxBytes: int64(len(data))}); err != nil {
		if rej, ok := kernel.AsRejection(err); ok {
			path := "/args/data"
			if f := rej.Fields[0]; f.Path != "/" {
				path += f.Path
			}
			return d, schemaError{kernel.Reject(rej.Code, path, rej.Fields[0].Reason)}
		}
		return d, err
	}
	value := reflect.New(field.Type.Elem())
	copyValue(value.Elem(), tagged.Elem())
	reflect.ValueOf(&d).Elem().FieldByIndex(field.Index).Set(value)
	return d, nil
}

func polCommands(c POL) *commandSet {
	type saveDraft struct {
		Kind            string          `json:"kind"`
		ID              string          `json:"id"`
		ExpectedVersion *int64          `json:"expected_version"`
		ValidFrom       string          `json:"valid_from"`
		ValidUntil      string          `json:"valid_until"`
		Data            json.RawMessage `json:"data"`
	}
	type rooted struct {
		Kind            string `json:"kind"`
		ID              string `json:"id"`
		ExpectedVersion *int64 `json:"expected_version"`
		Reason          string `json:"reason"`
	}
	type publish struct {
		Kind            string   `json:"kind"`
		ID              string   `json:"id"`
		ExpectedVersion *int64   `json:"expected_version"`
		Revision        int64    `json:"revision"`
		EvidenceIDs     []string `json:"evidence_ids"`
		Reason          string   `json:"reason"`
	}
	type issueNumber struct {
		Sequence     configRefJSON `json:"sequence"`
		BusinessRef  string        `json:"business_ref"`
		DocumentType string        `json:"document_type"`
	}
	type snapshot struct {
		ID      string          `json:"id"`
		Purpose string          `json:"purpose"`
		Refs    []configRefJSON `json:"refs"`
	}
	return &commandSet{bc: "pol", contract: polapi.Contract, auditor: c, audit: c.AuditPage, reconcile: reconciler(c.Reconcile), commands: map[string]commandFunc{
		polapi.CommandSaveDraft: handle(func(key string, a saveDraft) (polapi.SaveDraft, error) {
			v, err := version(a.ExpectedVersion)
			if err != nil {
				return polapi.SaveDraft{}, err
			}
			data, err := configData(a.Kind, a.Data)
			return polapi.SaveDraft{IdempotencyKey: key, Kind: a.Kind, ConfigID: a.ID, ExpectedVersion: v, ValidFrom: a.ValidFrom,
				ValidUntil: a.ValidUntil, Data: data}, err
		}, c.SaveDraft),
		polapi.CommandDiscardDraft: handle(func(key string, a rooted) (polapi.DiscardDraft, error) {
			v, err := version(a.ExpectedVersion)
			return polapi.DiscardDraft{IdempotencyKey: key, Kind: a.Kind, ConfigID: a.ID, ExpectedVersion: v, Reason: a.Reason}, err
		}, c.DiscardDraft),
		polapi.CommandPublish: handle(func(key string, a publish) (polapi.Publish, error) {
			v, err := version(a.ExpectedVersion)
			return polapi.Publish{IdempotencyKey: key, Kind: a.Kind, ConfigID: a.ID, ExpectedVersion: v, Revision: a.Revision,
				EvidenceIDs: a.EvidenceIDs, Reason: a.Reason}, err
		}, c.Publish),
		polapi.CommandRetire: handle(func(key string, a rooted) (polapi.Retire, error) {
			v, err := version(a.ExpectedVersion)
			return polapi.Retire{IdempotencyKey: key, Kind: a.Kind, ConfigID: a.ID, ExpectedVersion: v, Reason: a.Reason}, err
		}, c.Retire),
		polapi.CommandIssueNumber: handle(func(key string, a issueNumber) (polapi.IssueNumber, error) {
			return polapi.IssueNumber{IdempotencyKey: key, Sequence: a.Sequence.api(), BusinessRef: a.BusinessRef, DocumentType: a.DocumentType}, nil
		}, func(ctx context.Context, cmd polapi.IssueNumber) (polapi.Receipt, error) {
			// The route answers the closed receipt of every command; which sequence issued a number is
			// in the list of issued numbers.
			r, err := c.IssueNumber(ctx, cmd)
			return r.Receipt, err
		}),
		polapi.CommandCaptureSnapshot: handle(func(key string, a snapshot) (polapi.CaptureSnapshot, error) {
			cmd := polapi.CaptureSnapshot{IdempotencyKey: key, SnapshotID: a.ID, Purpose: a.Purpose}
			for _, r := range a.Refs {
				cmd.Refs = append(cmd.Refs, r.api())
			}
			return cmd, nil
		}, c.CaptureSnapshot),
	}}
}

type polRevisionJSON struct {
	Revision      int64           `json:"revision"`
	Status        string          `json:"status" enum:"working,active,superseded,retired,discarded"`
	ContentHash   string          `json:"content_hash"`
	ValidFrom     string          `json:"valid_from"`
	ValidUntil    string          `json:"valid_until,omitempty"`
	Data          json.RawMessage `json:"data"`
	SavedBy       actorView       `json:"saved_by"`
	SavedAt       string          `json:"saved_at"`
	PublishedBy   *actorView      `json:"published_by,omitempty"`
	PublishedAt   string          `json:"published_at,omitempty"`
	PublishReason string          `json:"publish_reason,omitempty"`
	EvidenceIDs   []string        `json:"evidence_ids,omitempty"`
	EndedAt       string          `json:"ended_at,omitempty"`
	EndedBy       *actorView      `json:"ended_by,omitempty"`
	EndReason     string          `json:"end_reason,omitempty"`
}

// polEventJSON is one command that changed a configuration (polapi.ConfigEvent). revision is
// absent when the audit trail does not account for the configuration's revisions.
type polEventJSON struct {
	Command        string    `json:"command"`
	Revision       int64     `json:"revision,omitempty"`
	Actor          actorView `json:"actor"`
	At             string    `json:"at"`
	Reason         string    `json:"reason,omitempty"`
	AuthorityEpoch int64     `json:"authority_epoch,omitempty"`
}

// polConfigJSON is what GET /pol/configs/<kind>/<id> answers, for every kind: data is the closed
// structure of the kind (components pol.<kind> of the OpenAPI document).
type polConfigJSON struct {
	OK              bool              `json:"ok"`
	Kind            string            `json:"kind"`
	ID              string            `json:"id"`
	RootVersion     int64             `json:"root_version"`
	WorkingRevision int64             `json:"working_revision"`
	ActiveRevision  int64             `json:"active_revision"`
	Revisions       []polRevisionJSON `json:"revisions"`
	History         []polEventJSON    `json:"history,omitempty"`
}

func dataJSON(d polapi.ConfigData) json.RawMessage {
	v := reflect.ValueOf(d)
	for i := range v.NumField() {
		f := v.Field(i)
		if f.IsNil() {
			continue
		}
		tagged := reflect.New(taggedType(f.Type().Elem()))
		copyValue(tagged.Elem(), f.Elem())
		b, err := json.Marshal(tagged.Interface())
		if err == nil {
			return b
		}
	}
	return json.RawMessage(`{}`)
}

func configView(v polapi.ConfigView) polConfigJSON {
	out := polConfigJSON{OK: true, Kind: v.Kind, ID: v.ConfigID, RootVersion: v.RootVersion, WorkingRevision: v.WorkingRevision,
		ActiveRevision: v.ActiveRevision, Revisions: []polRevisionJSON{}}
	for _, r := range v.Revisions {
		j := polRevisionJSON{Revision: r.Revision, Status: r.Status, ContentHash: r.ContentHash, ValidFrom: timestamp(r.ValidFrom),
			Data: dataJSON(r.Data), SavedBy: actorView{string(r.SavedBy.Kind), r.SavedBy.ID}, SavedAt: timestamp(r.SavedAt), EvidenceIDs: r.EvidenceIDs,
			PublishReason: r.PublishReason, EndReason: r.EndReason}
		if !r.ValidUntil.IsZero() {
			j.ValidUntil = timestamp(r.ValidUntil)
		}
		if r.PublishedBy.ID != "" {
			j.PublishedBy, j.PublishedAt = &actorView{string(r.PublishedBy.Kind), r.PublishedBy.ID}, timestamp(r.PublishedAt)
		}
		if !r.EndedAt.IsZero() {
			j.EndedAt = timestamp(r.EndedAt)
		}
		if r.EndedBy.ID != "" {
			j.EndedBy = &actorView{string(r.EndedBy.Kind), r.EndedBy.ID}
		}
		out.Revisions = append(out.Revisions, j)
	}
	for _, e := range v.History {
		out.History = append(out.History, polEventJSON{Command: e.Command, Revision: e.Revision, Actor: actorView{string(e.Actor.Kind), e.Actor.ID},
			At: timestamp(e.At), Reason: e.Reason, AuthorityEpoch: e.AuthorityEpoch})
	}
	return out
}

// snapshotJSON is a foundation snapshot as its read shows it, members in alphabetical order.
type snapshotJSON struct {
	CapturedAt  string              `json:"captured_at"`
	CapturedBy  actorView           `json:"captured_by"`
	ContentHash string              `json:"content_hash"`
	Entries     []snapshotEntryJSON `json:"entries"`
	OK          bool                `json:"ok"`
	Purpose     string              `json:"purpose" enum:"cost_estimate,quotation"`
	SnapshotID  string              `json:"snapshot_id"`
}

type snapshotEntryJSON struct {
	ContentHash string `json:"content_hash"`
	ID          string `json:"id"`
	Kind        string `json:"kind"`
	Revision    int64  `json:"revision"`
}

func snapshotView(v polapi.SnapshotView) snapshotJSON {
	out := snapshotJSON{CapturedAt: timestamp(v.CapturedAt), CapturedBy: actorView{string(v.CapturedBy.Kind), v.CapturedBy.ID},
		ContentHash: v.ContentHash, Entries: make([]snapshotEntryJSON, len(v.Entries)), OK: true, Purpose: v.Purpose, SnapshotID: v.SnapshotID}
	for i, e := range v.Entries {
		out.Entries[i] = snapshotEntryJSON{ContentHash: e.ContentHash, ID: e.Ref.ConfigID, Kind: e.Ref.Kind, Revision: e.Ref.Revision}
	}
	return out
}

// configRead answers GET /api/brant/v1/pol/configs/<kind>/<id>.
func (s *server) configRead(w http.ResponseWriter, r *http.Request) {
	v, err := s.cfg.POL.GetConfig(r.Context(), r.PathValue("kind"), r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, configView(v))
}

func (s *server) listConfigs(w http.ResponseWriter, r *http.Request) {
	p, limit, err := listRoutes["/api/brant/v1/pol/configs/{kind}"].params(r)
	var active bool
	if err == nil {
		active, err = flag(p, "active")
	}
	if err == nil {
		var page polapi.ConfigPage
		if page, err = s.cfg.POL.ListConfigs(r.Context(), polapi.ConfigQuery{Kind: r.PathValue("kind"), Search: p["q"], Active: active, After: p["after"], Limit: limit}); err == nil {
			writeJSON(w, http.StatusOK, okView(page))
			return
		}
	}
	s.fail(w, r, err)
}

// The reads of the workbench's 单据编号 page (S7-11, polapi.NumberingQueries).

// documentTypes answers GET /api/brant/v1/pol/document_types.
func (s *server) documentTypes(w http.ResponseWriter, r *http.Request) {
	if len(r.URL.Query()) != 0 {
		s.fail(w, r, kernel.Reject(kernel.CodeSchemaInvalid, "/", "no query parameter"))
		return
	}
	v, err := s.cfg.POL.DocumentTypeScheme(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, okView(v))
}

// numberPreview answers GET /api/brant/v1/pol/number_sequences/<id>/revisions/<revision>/preview.
func (s *server) numberPreview(w http.ResponseWriter, r *http.Request) {
	revision, err := revisionParam(r)
	if err == nil && len(r.URL.Query()) != 0 {
		err = kernel.Reject(kernel.CodeSchemaInvalid, "/", "no query parameter")
	}
	if err == nil {
		var v polapi.NumberPreview
		if v, err = s.cfg.POL.PreviewNumber(r.Context(), r.PathValue("id"), revision); err == nil {
			writeJSON(w, http.StatusOK, okView(v))
			return
		}
	}
	s.fail(w, r, err)
}

// listCounters answers GET /api/brant/v1/pol/number_counters.
func (s *server) listCounters(w http.ResponseWriter, r *http.Request) {
	p, limit, err := listRoutes["/api/brant/v1/pol/number_counters"].params(r)
	if err == nil {
		var page polapi.CounterPage
		if page, err = s.cfg.POL.ListCounters(r.Context(), polapi.CounterQuery{DocumentType: p["document_type"], After: p["after"], Limit: limit}); err == nil {
			writeJSON(w, http.StatusOK, okView(page))
			return
		}
	}
	s.fail(w, r, err)
}

// listIssuedNumbers answers GET /api/brant/v1/pol/issued_numbers.
func (s *server) listIssuedNumbers(w http.ResponseWriter, r *http.Request) {
	p, limit, err := listRoutes["/api/brant/v1/pol/issued_numbers"].params(r)
	if err == nil {
		var page polapi.IssuedNumberPage
		if page, err = s.cfg.POL.ListIssuedNumbers(r.Context(), polapi.IssuedNumberQuery{Number: p["number"], DocumentType: p["document_type"],
			BusinessRef: p["business_ref"], Period: p["period"], SequenceID: p["sequence_id"], After: p["after"], Limit: limit}); err == nil {
			writeJSON(w, http.StatusOK, okView(page))
			return
		}
	}
	s.fail(w, r, err)
}
