//go:build integration

package bootstrap_test

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"

	"go.idp.xyz/idp-brant/internal/bootstrap"
	evdapi "go.idp.xyz/idp-brant/internal/contexts/evd/api"
	fulapi "go.idp.xyz/idp-brant/internal/contexts/ful/api"
	trdapi "go.idp.xyz/idp-brant/internal/contexts/trd/api"
)

// EVD's sources and business files over HTTP (S7-06): each list shows a caller what the read by ID shows it — a file
// extract only with its file (CT16) — and a formal file with the document of TRD it holds.
func TestEVDLists(t *testing.T) {
	d := newDocWorld(t, false)
	w := d.world
	permissions := []string{evdapi.CommandRegisterSource, evdapi.CommandRegisterFile, "evd.read", "evd.audit"}
	l := newListProof(t, w, "trade", "evd.own", "evd.mate", permissions...)
	own, mate, lead := l.as("evd.own"), l.as("evd.mate"), l.as("proof.reader")

	// TRD's quotation and a sales contract, filed by EVD's own consumer and owned by the quote's owner, of team trade.
	o := d.activeOrder("quote.1")
	_, err := d.c.TRD.GenerateOrderDocument(d.author, d.generateCmd(o.ObjectID, 1, d.getOrder(o.ObjectID).OrderHash, trdapi.DocumentSalesContract, d.plain, d.scSeq))
	w.must(err)
	subs := w.c.EVD.Subscriptions()
	_, err = w.platform.ProvisionInbox(context.Background(), w.scope("company.A"), subs)
	w.must(err)
	ev := newOrderEvents(t, subs...)
	ev.copyFrom(w.scope("company.A"), trdapi.Source)
	ev.drain(ev.relay(5))

	file := func(ctx context.Context, id, name, supersedes string) {
		_, err := w.c.EVD.RegisterFile(ctx, evdapi.RegisterFile{IdempotencyKey: w.key(), FileID: id, FileName: name, MimeType: evdapi.MimeText,
			ContentBase64: base64.StdEncoding.EncodeToString([]byte("price list of " + id)), SupersedesFileID: supersedes})
		w.must(err)
	}
	source := func(ctx context.Context, cmd evdapi.RegisterSource) {
		cmd.IdempotencyKey = w.key()
		_, err := w.c.EVD.RegisterSource(ctx, cmd)
		w.must(err)
	}
	file(own, "file.own.1", "own.txt", "")
	file(own, "file.own.2", "own v2.txt", "file.own.1")
	file(mate, "file.mate.1", "mate.txt", "")
	file(lead, "file.lead.1", "mate v2.txt", "file.mate.1")
	mail := evdapi.RegisterSource{SourceID: "src.mail", SourceKind: evdapi.KindEmailText, Provider: "imap", AccountRef: "sales",
		ExternalMessageID: "msg-77", AuthorClaim: "Ada of Northwind", ContentText: "We need 120 shirts."}
	source(own, mail)
	source(own, mail) // registered again: one source, two imports
	// Long enough to be stored compressed, and one byte off, so that what PostgreSQL reads of it for the excerpt ends inside a character.
	source(mate, evdapi.RegisterSource{SourceID: "src.long", SourceKind: evdapi.KindManualText, ContentText: "A" + strings.Repeat("布", 3000)})
	source(lead, evdapi.RegisterSource{SourceID: "src.lead", SourceKind: evdapi.KindManualText, ContentText: "a call"})
	source(mate, evdapi.RegisterSource{SourceID: "src.x.own", SourceKind: evdapi.KindFileExtract, FileID: "file.own.2"})
	// An extract evd.own registered while it saw its team's files: it no longer sees the file, so not the extract.
	grant := bootstrap.Grant{Scope: w.scope("company.A"), Actor: actorRef("human", "evd.own"), Permissions: permissions, DataScope: "team", Team: "trade"}
	w.provision(grant)
	source(own, evdapi.RegisterSource{SourceID: "src.x.mate", SourceKind: evdapi.KindFileExtract, FileID: "file.mate.1"})
	grant.DataScope = "own"
	w.provision(grant)

	const sources, files = apiRoot + "/evd/sources", apiRoot + "/evd/files"
	at := oneOf(l.reader, sources, "sources", is("source_id", "src.long"))["registered_at"].(string)
	l.prove(t, provedList{route: sources, rows: "sources", id: by("source_id"), at: "registered_at", command: "evd/source.list",
		get: under(sources, "source_id"),
		filters: map[string]func(row) bool{"kind=file_extract": is("source_kind", "file_extract"), "provider=imap": is("source_id", "src.mail"),
			"file_id=file.mate.1": is("source_id", "src.x.mate"), "q=NORTHWIND": is("source_id", "src.mail"), "q=msg-77": is("source_id", "src.mail"),
			"q=src.x": is("source_kind", "file_extract"), "from=" + at: since("registered_at", at), "until=" + at: before("registered_at", at)}})
	at = oneOf(l.reader, files, "files", is("file_id", "file.mate.1"))["registered_at"].(string)
	l.prove(t, provedList{route: files, rows: "files", id: by("file_id"), at: "registered_at", command: "evd/file.list", get: under(files, "file_id"),
		// Of a shipment document: TestIssuedShipmentDocumentsAreListedAsFormalFiles.
		unmet: []string{"files[].formal.document_set_id", "files[].formal.language", "files[].formal.shipment_id"},
		filters: map[string]func(row) bool{"mime_type=text/plain&q=own": func(r row) bool { return strings.HasPrefix(r["file_id"].(string), "file.own") },
			"origin=formal": is("origin", "formal"), "origin=registered": is("origin", "registered"), "q=MATE%20V2": is("file_id", "file.lead.1"),
			"from=" + at: since("registered_at", at), "until=" + at: before("registered_at", at)}})

	if r := oneOf(l.reader, sources, "sources", is("source_id", "src.mail")); r["import_count"] != 2.0 || r["excerpt"] != mail.ContentText || r["owner_actor_id"] != "evd.own" {
		t.Errorf("the e-mail is listed %v", r)
	}
	if r := oneOf(l.reader, sources, "sources", is("source_id", "src.long")); r["excerpt"] != "A"+strings.Repeat("布", evdapi.ExcerptCharacters-1) {
		t.Errorf("a long text is listed %v", r)
	}
	if r := oneOf(l.reader, sources, "sources", is("source_id", "src.x.mate")); r["file_id"] != "file.mate.1" || r["file_name"] != "mate.txt" {
		t.Errorf("the extract is listed %v", r)
	}
	contract := oneOf(l.reader, files, "files", func(r row) bool {
		f, _ := r["formal"].(row)
		return f["kind"] == trdapi.DocumentSalesContract
	})
	if f := contract["formal"].(row); f["order_id"] != o.ObjectID || f["order_revision"] != 1.0 || f["quote_id"] != "quote.1" || f["business_revision"] != 1.0 ||
		contract["owner_actor_id"] != "editor" {
		t.Errorf("the sales contract is listed %v", contract)
	}
	// The read by ID says of a file all that the list says of it to the same caller, and whom a source belongs to.
	for who, c := range map[string]*client{"the reader": l.reader, "the owner": l.others["own"], "the team": l.others["team"]} {
		_, page := c.do(http.MethodGet, files, nil)
		for _, v := range page["files"].([]any) {
			listed := v.(row)
			_, read := c.do(http.MethodGet, files+"/"+listed["file_id"].(string), nil)
			if b, err := base64.StdEncoding.DecodeString(fmt.Sprint(read["content_base64"])); err != nil || float64(len(b)) != listed["size_bytes"] {
				t.Errorf("%s reads %d bytes of %v: %v", who, len(b), listed, err)
			}
			delete(read, "ok")
			delete(read, "content_base64")
			if !reflect.DeepEqual(read, listed) {
				t.Errorf("%s reads the file %v, listed %v", who, read, listed)
			}
		}
		_, page = c.do(http.MethodGet, sources, nil)
		for _, v := range page["sources"].([]any) {
			listed := v.(row)
			if _, read := c.do(http.MethodGet, sources+"/"+listed["source_id"].(string), nil); read["owner_actor_id"] != listed["owner_actor_id"] {
				t.Errorf("%s reads the source of %v, listed of %v", who, read["owner_actor_id"], listed["owner_actor_id"])
			}
		}
	}
	// Who sees a file learns that a newer version exists, and its ID only when it sees that file too.
	if r := oneOf(l.reader, files, "files", is("file_id", "file.mate.1")); r["superseded"] != true || r["superseded_by_file_id"] != "file.lead.1" {
		t.Errorf("a superseded file is listed %v", r)
	}
	if r := oneOf(l.others["team"], files, "files", is("file_id", "file.mate.1")); r["superseded"] != true || r["superseded_by_file_id"] != nil {
		t.Errorf("a superseded file is listed to its own team %v", r)
	}
}

// What a message brought belongs to whom the message belongs to, and filing the message changes that (EVD-INV-002). The
// lists follow: a person finds in them the sources and files the reads by ID show them and no others, an extract only
// with its file.
func TestEVDListsFollowAMessagesOwner(t *testing.T) {
	w := newWorld(t)
	person := func(id, dataScope, team string) context.Context {
		return w.provision(bootstrap.Grant{Scope: w.scope("company.A"), Actor: actorRef("human", id), Permissions: allPermissions, DataScope: authorizationScope(dataScope), Team: team})
	}
	readers := map[string]context.Context{"front.1": person("front.1", "team", "front"), "export.1": person("export.1", "own", "export"),
		"export.2": person("export.2", "team", "export"), "export.3": person("export.3", "own", "export"), "head.1": person("head.1", "company", "")}
	w.source(readers["export.1"], "src.1", "合成核实资料")
	w.party(readers["export.1"], "customer.e", true, "src.1")
	w.mailAccount("front").arrive(letter(heading("s@else.example", "new.buyer@else.example", "First contact"), "120 pcs",
		enclosure{"list.txt", evdapi.MimeText, []byte("sku.1 120")}))
	message := w.message(readers["front.1"], "First contact")
	text, file := message.Parts[0].SourceID, message.Parts[1].FileID
	_, err := w.c.EVD.RegisterSource(readers["front.1"], evdapi.RegisterSource{IdempotencyKey: w.key(), SourceID: "src.x", SourceKind: evdapi.KindFileExtract, FileID: file})
	w.must(err)

	listed := func(step, owner string, seenBy ...string) {
		t.Helper()
		for who, ctx := range readers {
			sources, err := w.c.EVD.ListSources(ctx, evdapi.SourceListQuery{})
			w.must(err)
			files, err := w.c.EVD.ListFiles(ctx, evdapi.FileListQuery{Origin: evdapi.FileOriginRegistered})
			w.must(err)
			owners := map[string]string{}
			for _, x := range sources.Sources {
				owners[x.SourceID] = x.OwnerActorID
			}
			for _, x := range files.Files {
				owners[x.FileID] = x.OwnerActorID
			}
			for _, id := range []string{"src.1", "src.x", text} {
				if v, err := w.c.EVD.GetSource(ctx, id); (owners[id] != "") != (err == nil) || v.OwnerActorID != owners[id] {
					t.Errorf("%s: %s finds source %s of %q, and reads it of %q: %v", step, who, id, owners[id], v.OwnerActorID, err)
				}
			}
			if v, err := w.c.EVD.GetFile(ctx, file); (owners[file] != "") != (err == nil) || v.OwnerActorID != owners[file] {
				t.Errorf("%s: %s finds the file of %q, and reads it of %q: %v", step, who, owners[file], v.OwnerActorID, err)
			}
			want := ""
			if slices.Contains(seenBy, who) {
				want = owner
			}
			if owners[text] != want || owners[file] != want {
				t.Errorf("%s: %s finds the text of %q and the file of %q, want %q", step, who, owners[text], owners[file], want)
			}
		}
	}
	listed("unfiled", mailActor.ID, "front.1", "head.1")
	_, err = w.c.EVD.FileMail(readers["head.1"], evdapi.FileMail{IdempotencyKey: w.key(), MessageID: message.MessageID, ExpectedVersion: 1, CustomerID: "customer.e"})
	w.must(err)
	listed("filed", "export.1", "export.1", "export.2", "head.1")
}

// A shipment document FUL issued is a formal file for each of its languages, listed with the document it holds (R96).
func TestIssuedShipmentDocumentsAreListedAsFormalFiles(t *testing.T) {
	w := newFulDocWorld(t)
	filing, _ := w.formalFiling()
	w.shipment("shipment.1", "commitment.1", "50")
	ci, err := w.ful.PrepareShipmentDocument(w.docs, w.ciCmd("docs.1", "shipment.1", 0))
	w.must(err)
	_, err = w.ful.PrepareShipmentDocument(w.docs, w.plCmd("docs.1", "shipment.1", 1))
	w.must(err)
	_, err = w.ful.IssueShipmentDocuments(w.docs, fulapi.IssueShipmentDocuments{IdempotencyKey: w.key(), DocumentSetID: "docs.1", ExpectedVersion: 2})
	w.must(err)
	filing(fulapi.Source)

	page, err := w.c.EVD.ListFiles(w.docs, evdapi.FileListQuery{Origin: evdapi.FileOriginFormal, Search: ci.Number})
	w.must(err)
	order := w.set("docs.1").Order
	var languages []string
	for _, x := range page.Files {
		languages = append(languages, x.Formal.Language)
		if want := (evdapi.FormalDocument{Kind: fulapi.DocumentCommercialInvoice, Number: ci.Number, OrderID: order.OrderID, OrderRevision: order.OrderRevision,
			DocumentSetID: "docs.1", Version: 1, Language: x.Formal.Language, ShipmentID: "shipment.1"}); *x.Formal != want || x.OwnerActorID != "docs.1" {
			t.Errorf("the invoice is listed %+v of %s, want %+v", *x.Formal, x.OwnerActorID, want)
		}
	}
	slices.Sort(languages)
	if !slices.Equal(languages, []string{fulapi.LanguageEn, fulapi.LanguageZhCN}) {
		t.Errorf("the invoice is listed in %v", languages)
	}
	all, err := w.c.EVD.ListFiles(w.docs, evdapi.FileListQuery{Origin: evdapi.FileOriginFormal})
	w.must(err)
	registered, err := w.c.EVD.ListFiles(w.docs, evdapi.FileListQuery{Origin: evdapi.FileOriginRegistered, Search: "docs.1"})
	w.must(err)
	if len(all.Files) != 4 || len(registered.Files) != 0 {
		t.Errorf("%d formal files, %d of them registered by a person", len(all.Files), len(registered.Files))
	}
	for _, x := range all.Files {
		if got, err := w.c.EVD.GetFile(w.docs, x.FileID); err != nil || !reflect.DeepEqual(got.FileSummary, x) || len(got.Content) != x.SizeBytes {
			t.Errorf("the file is listed %+v %+v and read %+v %+v: %v", x, x.Formal, got.FileSummary, got.Formal, err)
		}
	}
}
