package httpapi

import (
	"encoding/json"
	"errors"
	"maps"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"go.idp.xyz/idp-brant/internal/ai/approvalgrant"
	"go.idp.xyz/idp-brant/internal/ai/executionevidence"
	"go.idp.xyz/idp-brant/internal/ai/policy"
	catapi "go.idp.xyz/idp-brant/internal/contexts/cat/api"
	clmapi "go.idp.xyz/idp-brant/internal/contexts/clm/api"
	cnxapi "go.idp.xyz/idp-brant/internal/contexts/cnx/api"
	crmapi "go.idp.xyz/idp-brant/internal/contexts/crm/api"
	cstapi "go.idp.xyz/idp-brant/internal/contexts/cst/api"
	evdapi "go.idp.xyz/idp-brant/internal/contexts/evd/api"
	fulapi "go.idp.xyz/idp-brant/internal/contexts/ful/api"
	icoapi "go.idp.xyz/idp-brant/internal/contexts/ico/api"
	mfgapi "go.idp.xyz/idp-brant/internal/contexts/mfg/api"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	ptyapi "go.idp.xyz/idp-brant/internal/contexts/pty/api"
	purapi "go.idp.xyz/idp-brant/internal/contexts/pur/api"
	qltapi "go.idp.xyz/idp-brant/internal/contexts/qlt/api"
	stkapi "go.idp.xyz/idp-brant/internal/contexts/stk/api"
	stlapi "go.idp.xyz/idp-brant/internal/contexts/stl/api"
	supapi "go.idp.xyz/idp-brant/internal/contexts/sup/api"
	trdapi "go.idp.xyz/idp-brant/internal/contexts/trd/api"
	tskapi "go.idp.xyz/idp-brant/internal/contexts/tsk/api"
	"go.idp.xyz/idp-brant/internal/foundation/accounts"
	"go.idp.xyz/idp-brant/internal/foundation/plugin"
	"go.idp.xyz/idp-brant/internal/foundation/strictjson"
	"go.idp.xyz/idp-brant/internal/kernel"
	refapi "go.idp.xyz/idp-brant/internal/reference/api"
)

// OpenAPIPath is where the generated candidate OpenAPI 3.1 document is kept.
const OpenAPIPath = "contracts/openapi/brant-api.openapi.json"

// OpenAPI returns the candidate OpenAPI 3.1 document of the HTTP API, generated from the command
// tables and request structures the transport decodes, so it cannot drift from the code. Field
// formats (identifier patterns, lengths, decimal strings) and which fields a command requires are
// checked by the contexts' api packages; the document states the closed shape, the routes and the
// answers.
func OpenAPI() ([]byte, error) {
	sets := []*commandSet{evdCommands(struct{ EVD }{}), ptyCommands(struct{ PTY }{}), catCommands(struct{ CAT }{}),
		inqCommands(struct{ INQ }{}), polCommands(struct{ POL }{}), refCommands(struct{ REF }{}),
		supCommands(struct{ SUP }{}), cstCommands(struct{ CST }{}),
		trdCommands(struct{ TRD }{}), purCommands(struct{ PUR }{}), qltCommands(struct{ QLT }{})}
	sets = append(sets, stlCommands(struct{ STL }{}))
	sets = append(sets, cnxCommands(struct{ CNX }{}))
	sets = append(sets, fulCommands(struct{ FUL }{}))
	sets = append(sets, stkCommands(struct{ STK }{}))
	sets = append(sets, mfgCommands(struct{ MFG }{}))
	sets = append(sets, clmCommands(struct{ CLM }{}))
	sets = append(sets, crmCommands(struct{ CRM }{}))
	sets = append(sets, icoCommands(struct{ ICO }{}))
	sets = append(sets, tskCommands(struct{ TSK }{}), aiCommands(struct{ AI }{}), extCommands(struct{ EXT }{}))
	paths := map[string]any{}
	for _, set := range sets {
		names := make([]string, 0, len(set.commands))
		for n := range set.commands {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, n := range names {
			args := schemaOf(set.commands[n].args)
			if set.bc == "pol" && n == "config.save_draft" {
				args["properties"].(map[string]any)["data"] = polConfigData()
			}
			limit, values := MaxBody, strictjson.DefaultMaxValues
			if l := set.limits[n]; l.MaxBytes > int64(limit) {
				limit, values = int(l.MaxBytes), max(l.MaxValues, values)
			}
			ingress := "Request bodies are at most " + bytesText(limit) + " and " + strconv.Itoa(values) + " JSON values; duplicate keys, null, numbers that are not integers, unknown or case-variant members and empty strings are refused (SCHEMA_INVALID). Actor, tenant and company come from the bearer token. An actor of kind ai is refused on every writing route (PERMISSION_DENIED) before the body is read."
			body := map[string]any{"required": true, "content": map[string]any{"application/json": map[string]any{"schema": map[string]any{
				"type": "object", "additionalProperties": false, "required": []string{"contract", "command", "idempotency_key", "args"},
				"properties": map[string]any{
					"contract":        map[string]any{"const": set.contract},
					"command":         map[string]any{"const": n},
					"idempotency_key": map[string]any{"type": "string", "pattern": "^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$"},
					"args":            args,
				}}}}}
			paths["/api/brant/v1/"+set.bc+"/commands/"+n] = map[string]any{"post": map[string]any{
				"operationId": set.bc + "." + n,
				"tags":        []string{set.bc},
				"summary":     n,
				"description": ingress,
				"requestBody": body,
				"responses":   commandResponses(),
			}}
			if set.reconcilable(n) {
				description, reconcileBody := "The body is the request exactly as it was sent. Nothing is executed; the context's read permission and the caller's data scope are checked now. "+ingress, body
				if set.reconcilableByHash(n) {
					description = "The body is the request exactly as it was sent, or its envelope with the request hash in place of the arguments (ActionReconciliation v1: the SHA-256 of the business arguments the context's ledger records). Nothing is executed; the context's read permission and the caller's data scope are checked now. " + ingress
					byHash := map[string]any{"type": "object", "additionalProperties": false, "required": []string{"contract", "command", "idempotency_key", "request_hash"},
						"properties": map[string]any{
							"contract":        map[string]any{"const": set.contract},
							"command":         map[string]any{"const": n},
							"idempotency_key": map[string]any{"type": "string", "pattern": "^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$"},
							"request_hash":    map[string]any{"type": "string", "pattern": "^[0-9a-f]{64}$"},
						}}
					full := body["content"].(map[string]any)["application/json"].(map[string]any)["schema"]
					reconcileBody = map[string]any{"required": true, "content": map[string]any{"application/json": map[string]any{"schema": map[string]any{
						"oneOf": []any{full, byHash}}}}}
				}
				paths["/api/brant/v1/"+set.bc+"/commands/"+n+"/reconcile"] = map[string]any{"post": map[string]any{
					"operationId": set.bc + "." + n + ".reconcile",
					"tags":        []string{set.bc},
					"summary":     "What became of " + n + " sent with this idempotency key (动作对账)",
					"description": description,
					"requestBody": reconcileBody,
					"responses":   reconcileResponses(),
				}}
			}
			if c, ok := set.checks[n]; ok {
				responses := apiViewResponses(c.view)
				responses["200"].(map[string]any)["description"] = "What the command would answer; its problems are the answer, not an error."
				paths["/api/brant/v1/"+set.bc+"/commands/"+n+"/check"] = map[string]any{"post": map[string]any{
					"operationId": set.bc + "." + n + ".check",
					"tags":        []string{set.bc},
					"summary":     "What " + n + " would answer to this body now (预检)",
					"description": "Nothing is executed and the idempotency key is not used up; the command's permission is needed. " + ingress,
					"requestBody": body,
					"responses":   responses,
				}}
			}
		}
	}
	for _, r := range slices.Concat(reads, mailReads, stlReads, cnxReads, fulReads, stkReads, mfgReads, clmReads, crmReads, icoReads, tskReads, aiReads, workbenchReads) {
		get := map[string]any{"operationId": r.id, "tags": []string{r.tag}, "summary": r.summary, "responses": readResponses()}
		var params []any
		for _, p := range r.params {
			params = append(params, map[string]any{"name": p, "in": "path", "required": true, "schema": map[string]any{"type": "string"}})
		}
		for _, p := range readQuery[r.path] {
			params = append(params, map[string]any{"name": p, "in": "query", "required": false, "schema": map[string]any{"type": "integer", "minimum": 0}})
		}
		for _, p := range readRequiredQuery[r.path] {
			params = append(params, map[string]any{"name": p, "in": "query", "required": true, "schema": map[string]any{"type": "integer", "minimum": 1}})
		}
		for _, p := range readTextQuery[r.path] {
			schema := map[string]any{"type": "string", "minLength": 1}
			if p.values != nil {
				schema["enum"] = p.values
			}
			params = append(params, map[string]any{"name": p.name, "in": "query", "required": p.required, "schema": schema})
		}
		if l, ok := listRoutes[r.path]; ok {
			for _, f := range l.filters {
				schema := map[string]any{"type": "string", "minLength": 1}
				if values, ok := l.enums[f]; ok {
					schema["enum"] = values
				}
				if slices.Contains(l.times, f) {
					schema["format"] = "date-time"
				}
				if slices.Contains(l.days, f) {
					schema["format"] = "date"
				}
				if pattern, ok := l.patterns[f]; ok {
					schema["pattern"] = pattern
				}
				param := map[string]any{"name": f, "in": "query", "required": false, "schema": schema}
				if slices.Contains(l.several, f) {
					param["style"], param["explode"] = "form", true
					param["schema"] = map[string]any{"type": "array", "items": schema, "minItems": 1, "maxItems": len(l.enums[f]), "uniqueItems": true}
				}
				params = append(params, param)
			}
			for _, f := range l.flags {
				params = append(params, map[string]any{"name": f, "in": "query", "required": false, "schema": map[string]any{"type": "string", "enum": []string{"true"}}})
			}
			if l.repeated != "" {
				params = append(params, map[string]any{"name": l.repeated, "in": "query", "required": true, "style": "form", "explode": true,
					"schema": map[string]any{"type": "array", "minItems": 1, "maxItems": l.max, "items": map[string]any{"type": "string", "minLength": 1}}})
			} else if !l.unpaged {
				params = append(params,
					map[string]any{"name": "after", "in": "query", "required": false, "schema": map[string]any{"type": "string", "minLength": 1},
						"description": "The next of the previous page"},
					map[string]any{"name": "limit", "in": "query", "required": false,
						"schema": map[string]any{"type": "integer", "minimum": 1, "maximum": kernel.MaxListPage, "default": kernel.DefaultListPage}})
			}
			responses := listResponses(l.page)
			if r.path == auditPath {
				responses["404"] = readResponses()["404"] // a context this process does not serve
			}
			get["responses"] = responses
		}
		if view, ok := readViews[r.path]; ok {
			responses := viewResponses(view)
			if r.path == polConfigPath {
				schema := responses["200"].(map[string]any)["content"].(map[string]any)["application/json"].(map[string]any)["schema"].(map[string]any)
				revision := schema["properties"].(map[string]any)["revisions"].(map[string]any)["items"].(map[string]any)
				revision["properties"].(map[string]any)["data"] = polConfigData()
			}
			if r.path == aiBundlePath {
				schema := responses["200"].(map[string]any)["content"].(map[string]any)["application/json"].(map[string]any)["schema"].(map[string]any)
				schema["properties"].(map[string]any)["bundle"] = schemaOf(reflect.TypeFor[executionevidence.Bundle]())
			}
			get["responses"] = responses
		}
		if view, ok := apiViews[r.path]; ok {
			responses := apiViewResponses(view)
			schema := responses["200"].(map[string]any)["content"].(map[string]any)["application/json"].(map[string]any)["schema"].(map[string]any)
			for _, member := range neverWritten[r.path] {
				if !leaveOut(schema, member) {
					return nil, errors.New("httpapi: " + r.path + " never writes " + member + ", which its view does not name")
				}
			}
			if _, list := listRoutes[r.path]; list {
				// A list whose page has members a place never writes: its responses are a list's.
				list := listResponses(view)
				list["200"].(map[string]any)["content"].(map[string]any)["application/json"].(map[string]any)["schema"] = schema
				responses = list
			}
			get["responses"] = responses
		}
		if m, ok := memberViews[r.path]; ok {
			get["responses"] = memberViewResponses(m.owner, m.member, m.elem, m.tagged)
			if format, ok := memberOwnerFormats[r.path]; ok {
				schema := get["responses"].(map[string]any)["200"].(map[string]any)["content"].(map[string]any)["application/json"].(map[string]any)["schema"].(map[string]any)
				schema["properties"].(map[string]any)[m.owner] = map[string]any{"type": "string", "format": format}
			}
		}
		if r.path == replayPath {
			get["responses"] = replayResponses()
		}
		if r.path == stlGLExportFile {
			params = append(params, map[string]any{"name": "format", "in": "query", "required": true,
				"schema": map[string]any{"type": "string", "enum": stlapi.GLFormats}})
			get["responses"] = fileResponses("application/json", "text/csv")
		}
		if params != nil {
			get["parameters"] = params
		}
		method := "get"
		if r.post {
			method = "post"
		}
		paths[r.path] = map[string]any{method: get}
	}
	paths[StepPath] = stepOperation()
	paths["/healthz"] = map[string]any{"get": map[string]any{"operationId": "healthz", "security": []any{}, "responses": map[string]any{
		"200": map[string]any{"description": "The process serves requests."}}}}
	paths["/readyz"] = map[string]any{"get": map[string]any{"operationId": "readyz", "security": []any{}, "responses": map[string]any{
		"200": map[string]any{"description": "The process can answer business requests: it reaches its database and knows the identity provider's keys."},
		"503": map[string]any{"description": "It cannot; its log says why."}}}}
	schemas := map[string]any{
		"Receipt":        schemaOf(reflect.TypeFor[receipt]()),
		"StepReceipt":    schemaOf(reflect.TypeFor[stepReceipt]()),
		"Reconciliation": schemaOf(reflect.TypeFor[reconciliation]()),
		"Rejection":      schemaOf(reflect.TypeFor[rejection]()),
		"TransportError": schemaOf(reflect.TypeFor[transportError]()),
	}
	for k, t := range configDataTypes() {
		schemas["pol."+k] = schemaOf(t)
	}
	doc := map[string]any{
		"openapi": "3.1.0",
		"info": map[string]any{"title": "IDP Brant API", "version": "0.1.0-candidate",
			"description": "Candidate contract generated from internal/transport/httpapi (S1). Not a published interface."},
		"security": []any{map[string]any{"bearer": []any{}}},
		"paths":    paths,
		"components": map[string]any{
			"schemas":         schemas,
			"securitySchemes": map[string]any{"bearer": map[string]any{"type": "http", "scheme": "bearer", "bearerFormat": "JWT (OIDC access token, typ at+jwt)"}},
		},
	}
	b, err := json.MarshalIndent(doc, "", "  ")
	return append(b, '\n'), err
}

type readRoute struct {
	path, id, tag, summary string
	params                 []string
	post                   bool
}

var reads = []readRoute{
	{auditPath, "audit", "audit",
		"A page of the audit trail of one context in the caller's company (bc auth: of the platform's own reads, the accounts, roles and dead letters, for a person who holds auth.read), most recently recorded first: who did what to which object with which outcome, never what a request contained. actor_id, object_id, command and correlation_id keep the entries that name exactly this one, outcome, which may be given more than once, those of any of these; from (included) and until (excluded) bound when the entry was recorded. Reading the trail is not an entry of it. " +
			refusedObjects + " (?actor_id=, ?object_id=, ?command=, ?outcome=, ?correlation_id=, ?from=, ?until=, ?after=, ?limit=)", []string{"bc"}, false},
	{companyAuditPath, "audit.company", "audit",
		"A page of every audit trail of the caller's company the caller may read, as one, most recently recorded first, with the filters of GET /{bc}/audit: what an account did today is one question. bc says whose trail an entry is of (auth is that of the platform's own reads, ext that of the plugins) and seq is its place in that one. read names the trails the page was put together from and not_permitted those left out because the caller does not hold their permission ({bc}.audit, auth.read for auth); who may read none is refused PERMISSION_DENIED. An after of this read is not one of a single trail's. " +
			refusedObjects + " (?actor_id=, ?object_id=, ?command=, ?outcome=, ?correlation_id=, ?from=, ?until=, ?after=, ?limit=)", nil, false},
	{ownPermissions, "auth.permission.list", "auth",
		"The caller's own permissions in its company, with who the caller is and the part of the company's records it sees (own, team or company); it takes no parameter and answers about nobody else. A client uses it to show the work the caller may do; every command authorizes its caller again", nil, false},
	{accountNames, "auth.name.list", "auth",
		"What the accounts of the caller's company are called, closed ones included, in the order of their IDs: the operator gives the name (brant-admin assign -name). Every read says who did something by the account's ID; a page shows the name beside it. An account without a name is left out. For people only; it takes no parameter", nil, false},
	{"/api/brant/v1/ext/plugins", "ext.plugins", "ext", "Registered industry plugins and the caller's company activation, with who last changed its status and when", nil, false},
	{"/api/brant/v1/evd/sources/{id}", "evd.source.get", "evd", "A source with its content and imports", []string{"id"}, false},
	{"/api/brant/v1/evd/files/{id}", "evd.file.get", "evd", "A business file with its bytes in Base64, and what the list of files says of it", []string{"id"}, false},
	{"/api/brant/v1/evd/sources/{id}/extract", "evd.source.extract.get", "evd",
		"The located form of a file_extract source (brant-extract/1) with the file and the reader that read it; the caller's access to the source and to the file is re-checked (CT16)", []string{"id"}, false},
	{"/api/brant/v1/pty/parties", "pty.party.list", "pty",
		"A page of the parties the caller sees, most recently changed first; q keeps those whose name or ID contains the text (?status=, ?role=, ?q=, ?after=, ?limit=)", nil, false},
	{"/api/brant/v1/pty/contacts", "pty.contact.list", "pty",
		"A page of the contacts the caller sees, most recently changed first (?party_id=, ?status=, ?q=, ?after=, ?limit=)", nil, false},
	{ptyNames, "pty.name.list", "pty",
		"What up to 100 parties and contacts are called, each named by a repeated id: a page that shows their IDs shows the names in their place without reading each. Every ID is looked for among the parties and among the contacts the caller sees, as the lists of both show them; an ID that is in neither answer does not exist or is not shown to the caller (?id=, repeated)", nil, false},
	{"/api/brant/v1/cat/skus", "cat.sku.list", "cat",
		"A page of the SKUs the caller sees, most recently changed first; q keeps those whose name or ID contains the text (?status=, ?q=, ?after=, ?limit=)", nil, false},
	{"/api/brant/v1/cat/items", "cat.item.list", "cat",
		"A page of the company's styles, most recently changed first, each retired or with its latest revision's status; a style belongs to the company, so the data scope does not narrow the page; q keeps those whose style code or ID contains the text (?status=, ?document_profile=, ?q=, ?after=, ?limit=)", nil, false},
	{catNames, "cat.name.list", "cat",
		"What up to 100 SKUs and styles are called, each named by a repeated id: a page that shows their IDs shows the names, and a style's code, in their place without reading each. Every ID is looked for among the SKUs the caller sees and among the company's styles, as the lists of both show them; an ID that is in neither answer does not exist or is not shown to the caller (?id=, repeated)", nil, false},
	{"/api/brant/v1/cat/sample_approvals", "cat.sample_approval.list", "cat",
		"A page of the company's sample approvals, most recently changed first; a sample approval belongs to the company, so the data scope does not narrow the page. spec_revision is the SKU specification revision the latest revision names, which may be a draft beside the approval; approved_spec_revision is the one the approval binds and approved_at when it was given (0 and absent while none is approved) (?sku_id=, ?status=, ?stage=, ?after=, ?limit=)", nil, false},
	{"/api/brant/v1/pty/parties/{id}", "pty.party.get", "pty", "A party and its confirmed revisions", []string{"id"}, false},
	{"/api/brant/v1/pty/parties/{id}/screening", "pty.party_screening.get", "pty",
		"A party's screening: its status now as the guard decides it, every conclusion, positive and negative list entries", []string{"id"}, false},
	{"/api/brant/v1/pty/screenings/due", "pty.party_screening.due", "pty",
		"Confirmed parties whose screening is due at ?at= (a UTC timestamp, now by default)", nil, false},
	{"/api/brant/v1/pty/parties/{id}/trading_profile", "pty.trading_profile.get", "pty",
		"A party's trading profile in the caller's company: every revision with its terms, owner and pinned contacts", []string{"id"}, false},
	{"/api/brant/v1/pty/contacts/{id}", "pty.contact.get", "pty", "A contact", []string{"id"}, false},
	{"/api/brant/v1/cat/skus/{id}", "cat.sku.get", "cat", "A SKU and its specification revisions", []string{"id"}, false},
	{"/api/brant/v1/cat/item_code_mappings/{id}", "cat.item_code_mapping.get", "cat",
		"An item-code mapping: the party's code, every revision with its SKU specification and publication", []string{"id"}, false},
	{"/api/brant/v1/cat/declaration_profiles/{id}", "cat.declaration_profile.get", "cat",
		"A declaration profile: its SKU specification revision and code table version, every revision with its classification parts and verification", []string{"id"}, false},
	{"/api/brant/v1/cat/skus/{id}/declaration_profiles", "cat.declaration_profile.list", "cat",
		"The declaration profiles kept for a SKU, by specification revision and code table version", []string{"id"}, false},
	{"/api/brant/v1/cat/items/{id}", "cat.item.get", "cat",
		"A style, its color and size matrix and the technical parameters of each revision, including measured, and who retired it, when and why", []string{"id"}, false},
	{"/api/brant/v1/cat/sample_approvals/{id}", "cat.sample_approval.get", "cat",
		"A sample approval, the specification revision it binds, and its revocation history", []string{"id"}, false},
	{"/api/brant/v1/inq/rfqs", "inq.rfq.list", "inq",
		"A page of the customer RFQs the caller sees, most recently changed first, each with its formal number once its scope is confirmed; number keeps the inquiry that has this number, opportunity_id those that cite this CRM opportunity (?status=, ?customer_id=, ?opportunity_id=, ?number=, ?after=, ?limit=)", nil, false},
	{"/api/brant/v1/inq/rfqs/{id}", "inq.rfq.get", "inq",
		"A customer RFQ. number is its formal number, taken when its scope is confirmed: absent for a draft, and for an inquiry confirmed before inquiries were numbered", []string{"id"}, false},
	{"/api/brant/v1/pol/configs/{kind}", "pol.config.list", "pol",
		"A page of the configurations of a kind, most recently changed first, each with its active revision and no body; a bank account also states what it is (bank_account: whose it is, the bank, the number, masked but for the last four characters for a caller without pol.read_sensitive, the currency and the purpose, of the revision it names), and a caller whose data scope is narrower than the company finds the company's own accounts only (?q=, ?active=, ?after=, ?limit=)", []string{"kind"}, false},
	{"/api/brant/v1/pol/configs/{kind}/{id}", "pol.config.get", "pol",
		"A configuration and its revisions, oldest first, each with its data (the structure of the kind), who saved it last and when, who published it when with which evidence and reason, when it ended and, for a retired or discarded revision, who ended it and why; and history, the commands that changed the configuration as POL's audit trail recorded them (config.save_draft, config.publish, config.retire, config.discard_draft: actor, at, authority_epoch, the reason given, and the revision the command touched, absent when the trail does not account for the configuration's revisions). Bank accounts follow their own read rules", []string{"kind", "id"}, false},
	{"/api/brant/v1/pol/snapshots/{id}", "pol.snapshot.get", "pol", "A foundation snapshot", []string{"id"}, false},
	{"/api/brant/v1/pol/document_types", "pol.document_type.list", "pol",
		"The catalogue of the business documents that are numbered: each with its code, its name, its context, the commands at which its number is taken and those that take one today (numbered), its standard rule (standard_template, standard_reset), and every number sequence the company has of the type with what it is now (state: in_force, active when published and not valid now, draft, ended), the one in force first, the ended last. A document type has one numbering rule in a company: config.publish admits no second sequence of a type, so at most one is in_force or active, and it is the rule the commands that number the type use (a company from before that invariant may show several, and those commands are then refused until all but one are retired). A sequence with a draft states in draft what the publication of that draft would answer, as the preview of the draft does (revision, publication_refusal, rule_of_type, collides_with). A sequence in force states in current what it produces at at (template, reset, time_zone, period, last_value, next or next_refusal), from the functions the preview of that revision uses; standard_draft, the arguments of the config.save_draft that adopts the standard rule, is present when no sequence of the type is in force, published or a draft and the company's profile in force states its time zone", nil, false},
	{"/api/brant/v1/pol/number_sequences/{id}/revisions/{revision}/preview", "pol.number_sequence.preview", "pol",
		"What a stored revision of a number sequence produces, a draft included, as number.issue and config.publish would decide and issuing nothing: the template the numbering library is given, the reset it derives, the capacity; sequence_refusal, what number.issue answers at at for the revision itself (a draft is CONFIG_NOT_ACTIVE); numbers_at, the instant the numbers are formed for (at, or the first instant of the revision's validity when that has not begun; absent with the numbers, last_value included, for a revision that will never issue again), numbers_at_local, that instant in the sequence's time zone, and as of it the period, the counter's last_value, next (next_refusal when none can be formed), last_number of the period and next_period with its first instant and first number. For a draft, publication_refusal is what config.publish would answer at at whoever published it: the first rejection that depends on the stored draft and the company's state alone, from the command's own judgement (its content as today's rules judge it, CONFIG_EXPIRED at /args/revision while its validity does not contain at, its references, BUSINESS_KEY_CONFLICT at /args/data/document_type while another sequence is the numbering rule of its document type, with that sequence revision in rule_of_type, and BUSINESS_KEY_CONFLICT when another format the company published can form the same numbers, with that sequence revision in collides_with; both are stated also while an earlier rejection is the one answered). It does not cover what only a publication knows: the publisher's permission to publish the kind, the independence of the publisher from the draft's last editor (INDEPENDENT_REVIEW_REQUIRED), the expected version, and the evidence cited and whether the publisher reads it", []string{"id", "revision"}, false},
	{"/api/brant/v1/pol/number_counters", "pol.number_counter.list", "pol",
		"A page of the company's document number counters, most recently used first: per document type and period the last value issued and when (?document_type=, ?after=, ?limit=)", nil, false},
	{"/api/brant/v1/pol/issued_numbers", "pol.issued_number.list", "pol",
		"A page of the company's issued document numbers, most recently issued first: the number, its document type, period and counter value, the business reference it numbers, the sequence revision it was issued from, who issued it and when; number keeps the one number with that text, business_ref with document_type the number of that reference (?number=, ?document_type=, ?business_ref=, ?period=, ?sequence_id=, ?after=, ?limit=)", nil, false},
	{polNumbers, "pol.document_number.list", "pol",
		"The numbers of up to 100 documents, each named by a repeated ref <document type>:<business reference>: a page that shows the IDs of orders, contracts or purchase orders shows their numbers in their place without reading each. The document type is a code of pol/document_types (INVALID_KNOWN_VALUE otherwise); the business reference is everything after the first colon, as pol/issued_numbers states it: the ID of the document (for a proforma invoice the ID of its order, for an invoice and a packing list that of their document set), and for a quote its ID, a colon and the business revision, or its ID alone, which is answered with the number of its newest numbered revision (of its first 99). A document that is not in the answer has no number in the caller's company; the numbers of quotes and order amendments are in the lists of TRD (?ref=, repeated)", nil, false},
	{"/api/brant/v1/sup/supplier_rfqs", "sup.supplier_rfq.list", "sup",
		"A page of the supplier RFQs the caller sees, most recently changed first (?rfq_id=, ?supplier_id=, ?status=, ?after=, ?limit=)", nil, false},
	{"/api/brant/v1/sup/supplier_offers", "sup.supplier_offer.list", "sup",
		"A page of the supplier offers the caller sees, most recently changed first, each with its latest revision's status (?rfq_id=, ?supplier_id=, ?status=, ?after=, ?limit=)", nil, false},
	{"/api/brant/v1/sup/purchase_terms", "sup.purchase_terms.list", "sup",
		"A page of the purchase terms the caller sees, most recently changed first, each with its latest revision's status, supplier, source offer and validity, and active_revision, the revision in force (absent when none is); supplier_id and status narrow by the latest revision (?supplier_id=, ?status=, ?after=, ?limit=)", nil, false},
	{"/api/brant/v1/sup/supplier_rfqs/{id}", "sup.supplier_rfq.get", "sup", "A supplier RFQ", []string{"id"}, false},
	{"/api/brant/v1/sup/supplier_offers/{id}", "sup.supplier_offer.get", "sup", "A supplier offer and every revision", []string{"id"}, false},
	{"/api/brant/v1/sup/purchase_terms/{id}", "sup.purchase_terms.get", "sup", "Purchase terms and every revision", []string{"id"}, false},
	{"/api/brant/v1/sup/logistics_offers/{id}", "sup.logistics_offer.get", "sup", "A logistics offer and every revision", []string{"id"}, false},
	{"/api/brant/v1/cst/costing_contexts", "cst.costing_context.list", "cst",
		"A page of the costing contexts the caller sees, most recently changed first; status and RFQ are those of the latest revision (?rfq_id=, ?status=, ?after=, ?limit=)", nil, false},
	{"/api/brant/v1/cst/cost_scenarios", "cst.cost_scenario.list", "cst",
		"A page of the cost scenarios the caller sees, most recently changed first; rfq_id keeps those whose costing context revision names the RFQ, when the caller sees that costing context (?context_id=, ?rfq_id=, ?status=, ?after=, ?limit=)", nil, false},
	{"/api/brant/v1/cst/cost_snapshots", "cst.cost_snapshot.list", "cst",
		"A page of the cost snapshots the caller sees, most recently frozen first, each with its scenario, result hash, total and what an industry costing states; a snapshot the read by ID would refuse the caller (PERMISSION_DENIED: an input the caller does not read) is listed with restricted true and only its ID, scenario, owner, freeze time and supersession links; whether one may be adopted now is its adoptability read (?rfq_id=, ?scenario_id=, ?after=, ?limit=)", nil, false},
	{"/api/brant/v1/cst/cost_boms", "cst.cost_bom.list", "cst",
		"A page of the cost BOMs the caller sees, most recently changed first; q keeps those whose ID contains the text (?status=, ?item_id=, ?sku_id=, ?document_profile=, ?q=, ?after=, ?limit=)", nil, false},
	{"/api/brant/v1/cst/costing_contexts/{id}", "cst.costing_context.get", "cst", "A costing context and every revision", []string{"id"}, false},
	{"/api/brant/v1/cst/measurements/{id}", "cst.measurement.get", "cst", "A measurement and every revision", []string{"id"}, false},
	{"/api/brant/v1/cst/cost_scenarios/{id}", "cst.cost_scenario.get", "cst", "A cost scenario: its draft and the summaries of its evaluations; the summary of an evaluation the read by ID would refuse the caller (PERMISSION_DENIED: an input the caller does not read) has restricted true and only its ID, number, scenario version, who made it and when", []string{"id"}, false},
	{"/api/brant/v1/cst/cost_evaluations/{id}", "cst.cost_evaluation.get", "cst",
		"One evaluation with its normalized input and result; access to every bound input is re-checked", []string{"id"}, false},
	{"/api/brant/v1/cst/cost_snapshots/{id}", "cst.cost_snapshot.get", "cst",
		"A frozen cost snapshot with its document, inputs and the current standing of its sources", []string{"id"}, false},
	{"/api/brant/v1/cst/cost_snapshots/{id}/adoptability", "cst.cost_snapshot.query", "cst",
		"Whether the snapshot may be adopted now, as AdoptabilityGuard v1 decides it (Python snapshot_query)", []string{"id"}, false},
	{"/api/brant/v1/cst/source_attestations/{id}", "cst.source_attestation.get", "cst", "A source attestation or denial", []string{"id"}, false},
	{cstSubstitutions, "cst.cost_bom_substitution.list", "cst",
		"A page of the material substitutions requested of the cost BOMs the caller sees, most recently requested first (a decided one keeps its place), each as the read of its cost BOM states it, with the BOM's ID, style and SKU, and caller_involved when the caller requested it, so that the decision is someone else's; requested is the status of those cost_bom.substitution.decide takes (?status=, ?bom_id=, ?after=, ?limit=)", nil, false},
	{"/api/brant/v1/cst/cost_boms/{id}", "cst.cost_bom.get", "cst",
		"A cost BOM with every revision — its lines, size grades and surcharges, the hash verification froze, and from when a sample approval must date — and the substitutions requested of it", []string{"id"}, false},
	{"/api/brant/v1/trd/quotes", "trd.quote.list", "trd",
		"A page of the quotes the caller sees, most recently changed first; status, customer and RFQ are those of the latest revision; active_expires_at is the validity end of the active revision (absent when none is active) and active_expired whether it had come at checked_at, as quote.ready judges it; awaiting_decision is the review quote.review.decide can still take a decision on: who submitted it and when, whether the margin needs an exception, exception_only when the review is approved and only that exception is missing, and caller_involved when the caller contributed to, froze or submitted the revision, so that the decision is someone else's; quote_number is the formal number of revision quote_number_revision, the active one or the one that was active last (both absent while none ever was); currency, payable_minor and minor_units are the payable total of revision amount_revision, the latest with a calculation, in minor units of the currency, minor_units of them after the decimal point (absent while no revision was frozen); awaiting_response keeps the quotes whose active revision has no customer response, active_expired those whose active revision had expired at checked_at, awaiting_decision=true those with an awaiting_decision, quote_number the quote a revision of which has this number, also a superseded one (?status=, ?customer_id=, ?rfq_id=, ?quote_number=, ?awaiting_response=true, ?active_expired=true, ?awaiting_decision=true, ?after=, ?limit=)", nil, false},
	{trdAmendments, "trd.order_amendment.list", "trd",
		"A page of the amendments of the orders the caller sees, most recently created first (an amendment that is submitted, decided or applied keeps its place), each with its order's number, status and current revision, its status (pending_approval while it waits for order.amendment.decide), the revision it binds and whether the order has moved past it (stale), who submitted and decided it and when, and caller_involved when the caller prepared or submitted it, so that the decision is someone else's; its formal number is absent until it is applied; its content and impact assessment are in the read of the order; an amendment ID is unique within its order (?status=, ?order_id=, ?number=, ?after=, ?limit=)", nil, false},
	{"/api/brant/v1/trd/customer_responses", "trd.customer_response.list", "trd",
		"A page of the recorded customer responses the caller sees, most recently recorded first, without what the customer wrote; quote_number is the formal number of the revision a response answers (?quote_id=, ?classification=, ?unverified=true, ?after=, ?limit=)", nil, false},
	{"/api/brant/v1/trd/rfq_coverage", "trd.quote.rfq_coverage", "trd",
		"Which of the named RFQs already have a live quote the caller sees (?rfq_id= once per RFQ, at most 50)", nil, false},
	{"/api/brant/v1/trd/orders", "trd.order.list", "trd",
		"A page of the orders the caller sees, most recently changed first; open_review keeps the orders with a review waiting for a decision, and awaiting_decision states who asked for that review and when, with caller_involved when the caller prepared the order or asked for the review, so that the decision is someone else's; order_number keeps the order that has this number of its own, old_number the opening orders that had this one in the old system (its case aside). order_number is the order's own formal number, absent until it has one; quote_number is the number of the quote it converts, and number that same value under its earlier name; customer_id is that quote's customer; currency, payable_minor and minor_units are the payable total of the current revision in minor units of the currency, minor_units of them after the decimal point; activated_at is when the order became active, absent when it never did. An order brought in from an old system has origin opening, old_number and cutoff_at and no quote member (?status=, ?quote_id=, ?customer_id=, ?order_number=, ?old_number=, ?open_review=true, ?after=, ?limit=)", nil, false},
	{"/api/brant/v1/trd/quotes/{id}", "trd.quote.get", "trd",
		"A quote: root versions, object control, every revision with its calculation, reviews, approvals, holds and the conversion slot", []string{"id"}, false},
	{"/api/brant/v1/trd/quotes/{id}/active", "trd.quote.active.get", "trd", "The quote's active formal revision", []string{"id"}, false},
	{"/api/brant/v1/trd/quotes/{id}/approvals/{approval_id}/check", "trd.quote.approval.check", "trd",
		"Whether an approval releases its revision now (a refusal is a code in the answer, not an error)", []string{"id", "approval_id"}, false},
	{"/api/brant/v1/trd/quotes/{id}/revisions/{revision}/document", "trd.quote.document.get", "trd",
		"A formal quote document: its binding and bytes (Base64), verified on read", []string{"id", "revision"}, false},
	{"/api/brant/v1/trd/quotes/{id}/ready", "trd.quote.ready", "trd",
		"Whether a revision (?business_revision=, the active one by default) serves the next step now: every check that fails is a reason (quote_ready)", []string{"id"}, false},
	{"/api/brant/v1/trd/quotes/{id}/goal_readiness", "trd.goal.readiness", "trd",
		"GoalReadiness v1 (?goal=quote_ready|order_active, required; goal_version=1; business_revision, customer_id, rfq_id optional): every Q01 assertion the goal requires (baseline 15.4) as satisfied, unsatisfied, unknown or error with its checks and evidence, and the outcome; order_active names the root's full_v1 order", []string{"id"}, false},
	{"/api/brant/v1/trd/quotes/{id}/history", "trd.quote.history", "trd", "A page of the quote's revisions with their events (?after=, ?limit=)", []string{"id"}, false},
	{"/api/brant/v1/trd/quotes/{id}/approvals", "trd.quote.approval.history", "trd",
		"A page of the quote's review requests and approvals with their effectivity events (?after=, ?limit=)", []string{"id"}, false},
	{"/api/brant/v1/trd/quotes/{id}/documents", "trd.quote.document.history", "trd",
		"A page of the quote's formal documents with their integrity now (?after=, ?limit=)", []string{"id"}, false},
	{"/api/brant/v1/trd/quotes/{id}/commits", "trd.quote.commit.history", "trd", "A page of the quote's commit evidence (?after=, ?limit=)", []string{"id"}, false},
	{"/api/brant/v1/trd/quotes/{id}/outbox", "trd.quote.outbox.history", "trd",
		"A page of the Outbox events of the quote, its responses and acceptances with their relay state; external delivery is not started (?after=, ?limit=)", []string{"id"}, false},
	{"/api/brant/v1/trd/quotes/{id}/revisions/{revision}/dispatch_preflight", "trd.quote.dispatch.preflight", "trd",
		"What must hold before the formal document of a revision is sent to the customer, checked now, and whether it was mailed (external_delivery)", []string{"id", "revision"}, false},
	{"/api/brant/v1/trd/quotes/{id}/revisions/{revision}/dispatch_target", "trd.quote.dispatch.target", "trd",
		"The recipient snapshot of a revision, the contact's mail addresses, whether the company sends mail and may send this revision now, and the mails that carry its formal document with when the mail server took each and whether it came back", []string{"id", "revision"}, false},
	{"/api/brant/v1/trd/orders/{id}", "trd.order.get", "trd",
		"A sales order: its binding, the exact snapshot bytes (verified on read), reviews with acknowledged risks, commit evidence and closure. order_number is the order's own formal number, the number of its sales contract, taken when the order is activated or its sales contract generated, whichever is first: absent before, and for an order activated before orders were numbered that has no sales contract. quote_number is the number of the quote it converts; number is that same value under its earlier name. An applied amendment carries its own number. An order brought in from an old system has origin opening, and opening says what it is the remainder of: its old number, contract date, cutoff, evidence and, line by line, what was contracted and shipped before; every member of a quote or an acceptance is absent", []string{"id"}, false},
	{"/api/brant/v1/trd/orders/{id}/check", "trd.order.check", "trd",
		"The checks order.activate would make now on ?review_id= (none: the source and upstream risks only); a refusal is the answer", []string{"id"}, false},
	{"/api/brant/v1/trd/orders/{id}/snapshot", "trd.order.snapshot.get", "trd",
		"What OrderCommercialSnapshot v1 tells STL, CNX and FUL of a draft or active order at its current revision, from what TRD sealed: binding, state, terms with address roles and the payment plan with its credit portion, lines, charges, totals, S/C and PI references and the analysis rate (code REFERENCE_INVALID when the sealed revision is not intact); of an active order also what each amendment pending approval or approved would make of it (proposed): the order revision and hash credit.reserve binds before order.amendment.apply when the amendment asks more credit, its stages, credit portion and totals, or the reason (code) why it cannot be applied now", []string{"id"}, false},
	{"/api/brant/v1/trd/orders/{id}/revisions/{revision}/documents/{kind}", "trd.order.document.get", "trd",
		"The export sales contract (sales_contract) or proforma invoice (proforma_invoice) of an order revision: binding, signed copies and bytes (Base64), verified on read", []string{"id", "revision", "kind"}, false},
	{"/api/brant/v1/trd/rfqs/{id}/price_proposal", "trd.quote.price_proposal", "trd",
		"The price proposal of a ready RFQ's lines (?currency=, the quote currency's code; pricing_policy_id and pricing_policy_revision, the pricing policy the quote binds; cost_snapshot_id with cost_snapshot_result_hash, the cost snapshot it adopts, optional; customer_id optional, the RFQ's customer): per line the sales price in force for its SKU (the customer's own before the general one), otherwise the snapshot's unit cost ÷ (1 − the policy's target margin) rounded HALF_UP to the currency's minor units, otherwise none with the reason; with the margin the price gives on the snapshot's cost and whether it is under the policy's minimum margin; and quote_valid_days with expires_at_latest, the latest expires_at the policy lets a quote drafted now have. It is a proposal: quote.save_draft takes the price and the expiry its author sends", []string{"id"}, false},
	{"/api/brant/v1/trd/customer_responses/{id}", "trd.customer_response.get", "trd", "A customer response and its acceptances", []string{"id"}, false},
	{"/api/brant/v1/trd/acceptances/{id}", "trd.acceptance.get", "trd", "An acceptance and its effectivity history", []string{"id"}, false},
	{purDrafts, "pur.purchase_draft.list", "pur",
		"A page of the purchase drafts the caller sees, most recently prepared first (a draft that is voided keeps its place), each with its status (prepared or voided; whether its supply's validity has ended is for the reader to see from supply_valid_until), the sales order and revision it binds, its supplier, currency, number of lines, who owns it and when it was prepared and voided; a draft the caller sees whose read by ID would answer REFERENCE_INVALID (its record is not intact, or the caller no longer reads its order or a supply condition it binds) is listed with restricted true and only its ID, owner and preparation time, and with any filter is not listed at all (a page shorter than its limit that has a next means matching rows were left out); supplier_id and order_id keep the drafts of one supplier or sales order, q those whose ID contains the text; from (included) and until (not included) are UTC timestamps that bound the preparation (?status=, ?supplier_id=, ?order_id=, ?q=, ?from=, ?until=, ?after=, ?limit=)", nil, false},
	{purCommitments, "pur.purchase_commitment.page", "pur",
		"A page of the purchase commitments the caller sees, most recently changed first, each with its purchase order number once it has one (from its issue, or from its paper when that is made first), its stored status (requested, approved, rejected, revoked, issued, confirmed or cancelled; whether an approval has run out is for the reader to see from valid_until), its revision in force, its draft, the sales order it serves, its supplier and currency, the total with tax of what it buys at that revision (gross_minor, in minor units of the currency, minor_units of them after the decimal point; a cancelled commitment keeps it), who owns it, who asked for it and when it was requested, decided, issued, sent and cancelled, with caller_involved when the caller prepared its draft or asked for it, so that the decision is someone else's; a commitment the caller sees whose read by ID would answer REFERENCE_INVALID (the caller no longer reads its order) is listed with restricted true and only its ID, owner and time of last change, and with any filter is not listed at all (a page shorter than its limit that has a next means matching rows were left out); supplier_id, order_id and draft_id keep the commitments of one supplier, sales order or draft, number the one that has this purchase order number, q those whose ID or purchase order number contains the text; from (included) and until (not included) are UTC timestamps that bound the request (?status=, ?supplier_id=, ?order_id=, ?draft_id=, ?number=, ?q=, ?from=, ?until=, ?after=, ?limit=)", nil, false},
	{purDeliveries, "pur.supplier_delivery.page", "pur",
		"A page of the supplier deliveries the caller sees, most recently changed first, each with its formal number once a version of it is verified, its status as the read by ID states it (verified while a version is the verified one, otherwise recorded or rejected as its latest claim), its commitment with the purchase order number, sales order and supplier, its latest, verified and pending versions, and the hand-over place, time and supplier's reference its latest version states; quantities are in the read by ID; a delivery the caller sees whose read by ID would answer REFERENCE_INVALID (the caller no longer reads its order) is listed with restricted true and only its ID, owner and time of last change, and with any filter is not listed at all (a page shorter than its limit that has a next means matching rows were left out); pending keeps the deliveries with a claim that awaits its verification, commitment_id, supplier_id and order_id those of one commitment, supplier or sales order, number the one that has this number, q those whose ID or number contains the text; from (included) and until (not included) are UTC timestamps that bound the hand-over the latest version states (?status=, ?pending=true, ?commitment_id=, ?supplier_id=, ?order_id=, ?number=, ?q=, ?from=, ?until=, ?after=, ?limit=)", nil, false},
	{purChanges, "pur.purchase_commitment_change.page", "pur",
		"A page of the changes of the purchase commitments the caller sees, most recently prepared first (a change that is decided or applied keeps its place), each with its commitment and purchase order number, its status (draft while it waits for purchase.commitment.change.decide), the commitment revision it is bound to, the sales order, supplier, currency and reason, who prepared and decided it and when it was prepared, decided and applied, and caller_involved when the caller prepared it or asked for the commitment, so that the decision is someone else's; its formal number is absent until it is applied; a change whose read by ID would answer REFERENCE_INVALID (the caller no longer reads the commitment's order) is listed with restricted true and only its ID, the commitment's owner and the preparation time, and with any filter is not listed at all (a page shorter than its limit that has a next means matching rows were left out) (?status=, ?commitment_id=, ?supplier_id=, ?order_id=, ?number=, ?after=, ?limit=)", nil, false},
	{purDispositions, "pur.purchase_commitment_disposition.page", "pur",
		"A page of the dispositions of delivered goods of the purchase commitments the caller sees, most recently requested first (a decided one keeps its place), each with its commitment and purchase order number, the order line, what is to become of the goods (return_to_supplier, write_off or hold_for_reuse), the quantity and unit, the reason, its status (requested while it waits for purchase.commitment.disposition.decide), who asked for it and who decided and when, and caller_involved when the caller asked for it, so that the decision is someone else's; its evidence is in the read of its commitment; a disposition of a commitment whose read by ID would answer REFERENCE_INVALID is listed with restricted true and only its ID, the commitment's owner and the time of the request, and with any filter is not listed at all (a page shorter than its limit that has a next means matching rows were left out) (?status=, ?commitment_id=, ?order_id=, ?after=, ?limit=)", nil, false},
	{purReviews, "pur.allocation_review.page", "pur",
		"A page of the allocation reviews of the sales orders the caller reads, most recently opened first (a review that is settled or superseded keeps its place), each with the order and the revision it follows, what happened to the order (cause), its status (open while it waits for allocation_review.settle), the number of its items, the role that settles it, when it was opened, who settled it and when, and the review of a later order change that superseded it; order_id keeps the reviews of one order (?status=, ?cause=, ?order_id=, ?after=, ?limit=)", nil, false},
	{purCoverage, "pur.demand_allocation.coverage", "pur",
		"How far up to 50 sales orders are allocated to purchase drafts, each named by a repeated order_id: for every named order the caller reads, the number of lines of its current revision, how many of them are allocated in full, in part, not at all and above what the order needs now, the lines the revision no longer has of which something is still allocated, and TRD's reason when the order takes no new purchase work; an order that is not in the answer does not exist or is not shown to the caller (?order_id=, repeated)", nil, false},
	{"/api/brant/v1/pur/purchase_drafts/{id}", "pur.purchase_draft.get", "pur",
		"A purchase draft: its state now (prepared, supply_expired or voided), the exact document its hash covers, lines, totals and void; the caller's access to the order and every supply condition is re-checked", []string{"id"}, false},
	{"/api/brant/v1/pur/orders/{id}/allocations", "pur.demand_allocation.get", "pur",
		"The demand allocation of every drafted line of a sales order: demand, allocated, remaining and the drafts holding it", []string{"id"}, false},
	{"/api/brant/v1/pur/purchase_commitments/{id}", "pur.purchase_commitment.get", "pur",
		"A purchase commitment: its draft and order binding, its state now (requested, approved, expired, rejected, revoked, issued, confirmed or cancelled), the decision with its validity and acknowledged deviations, the revocation, the purchase order number (from the issue or the first paper, whichever comes first) and the evidence of sending, the supplier's confirmations, the revision in force with what it buys of each line and the verified deliveries (fulfilled when all are delivered), the revisions changes and the cancellation made, and the cancellation, and the dispositions of its delivered goods (requested, approved or rejected; S5R-D05), and the papers made of it for the supplier (documents: revision, language, number, day, and whether it is the one to send now); the caller's access to the order is re-checked", []string{"id"}, false},
	{"/api/brant/v1/pur/purchase_commitments/{id}/revisions/{revision}/documents/{language}", "pur.purchase_commitment.document.get", "pur",
		"The paper of a purchase order for its supplier, of one revision in one language (zh-CN or en): its binding (number, day, template, renderer, SHA-256), who made it, its commit evidence, whether it is the paper to send now (current), and its bytes (Base64), verified on read; the caller's access to the order is re-checked", []string{"id", "revision", "language"}, false},
	{"/api/brant/v1/pur/orders/{id}/commitments", "pur.purchase_commitment.list", "pur",
		"The purchase commitments of a sales order the caller sees, by commitment ID", []string{"id"}, false},
	{"/api/brant/v1/pur/supplier_deliveries/{id}", "pur.supplier_delivery.get", "pur",
		"A supplier delivery on the direct delivery route: its commitment, its status now, the version verified now and the one awaiting verification, and every version with its claimed and verified quantities, handover, evidence, decision and supersession; the caller's access to the order is re-checked", []string{"id"}, false},
	{"/api/brant/v1/pur/purchase_commitments/{id}/deliveries", "pur.supplier_delivery.list", "pur",
		"The supplier deliveries of a purchase commitment, by delivery ID, and for each commitment line what it buys, what is verified now and what may still be verified (claims never count)", []string{"id"}, false},
	{"/api/brant/v1/pur/purchase_commitment_changes/{id}", "pur.purchase_commitment_change.get", "pur",
		"A purchase commitment change: the commitment revision it is bound to, its state (draft, approved, rejected or applied), the proposed revision's exact document its hash covers, lines and deviations, the reason and supplier evidence, the decision with its acknowledgements and the application; the caller's access to the order is re-checked", []string{"id"}, false},
	{"/api/brant/v1/pur/purchase_commitments/{id}/changes", "pur.purchase_commitment_change.list", "pur",
		"The changes of a purchase commitment, by change ID", []string{"id"}, false},
	{purReviews + "/{id}", "pur.allocation_review.get", "pur",
		"An allocation review after an order change: the order revision, change and TRD event it follows, its state (open, settled or superseded) and responsible role, every item — an order line allocated above what the order now needs, a prepared draft holding it, an issued or confirmed commitment buying on it — with what PUR knew of it then, and each item's disposition with the voided draft, applied change or cancelled commitment it names; the caller's access to the order is re-checked", []string{"id"}, false},
	{"/api/brant/v1/pur/orders/{id}/allocation_reviews", "pur.allocation_review.list", "pur",
		"The allocation reviews of a sales order, by order version", []string{"id"}, false},
	{qltInspections, "qlt.inspection.list", "qlt",
		"A page of the inspections the caller sees, most recently recorded first (an inspection that is disposed of or superseded keeps its place), each with its formal number (absent for one recorded before inspections were numbered), status (recorded, disposed or superseded), its subject (kind, ID and line) with the supplier, sales order line, SKU and unit bound, the inspected, conforming and nonconforming quantities, the sampling method, the inspector (our inspector or the external agency), when it was inspected, recorded, disposed of and superseded, and the inspections it supersedes and is superseded by; an inspection the caller sees whose read by ID would refuse (REFERENCE_INVALID: the caller no longer reads its subject, its standard or a source it cites; PERMISSION_DENIED: the caller may not read sources at all) is listed with restricted true and only its ID, owner and record time, and with any filter is not listed at all (a page shorter than its limit that has a next means matching rows were left out); nonconforming keeps the inspections that found a nonconforming quantity, subject_kind, subject_id and subject_line_id (which needs subject_id) those of a subject, supplier_id and order_id those of one supplier or sales order, number the one that has this number, q those whose ID or number contains the text; from (included) and until (not included) are UTC timestamps that bound the time of the inspection (?status=, ?nonconforming=true, ?subject_kind=, ?subject_id=, ?subject_line_id=, ?supplier_id=, ?order_id=, ?number=, ?q=, ?from=, ?until=, ?after=, ?limit=)", nil, false},
	{qltReleases, "qlt.quality_release.list", "qlt",
		"A page of the quality releases the caller sees, most recently granted first (a release that is revoked keeps its place), each with its stored status (granted or revoked; whether a granted release is valid now is for the reader to see from valid_from and valid_until), its subject (kind, ID and line) with the supplier, sales order line, SKU and unit bound, the quantity released and what of it by an approved concession, its validity, the inspections it was judged on, who owns it and when it was granted and revoked; a release the caller sees whose read by ID would answer REFERENCE_INVALID (the caller no longer reads its subject) is listed with restricted true and only its ID, owner and grant time, and with any filter is not listed at all (a page shorter than its limit that has a next means matching rows were left out); subject_kind, subject_id and subject_line_id (which needs subject_id) keep the releases of a subject, supplier_id and order_id those of one supplier or sales order, inspection_id those judged on that inspection, q those whose ID contains the text (?status=, ?subject_kind=, ?subject_id=, ?subject_line_id=, ?supplier_id=, ?order_id=, ?inspection_id=, ?q=, ?after=, ?limit=)", nil, false},
	{qltSubjects, "qlt.inspection_subject.list", "qlt",
		"A page of the purchase commitments that are issued or confirmed and of which a line waits for quality, most recently changed first: waiting inspection keeps those with a line that no valid inspection covers in full, release those with a line of which something conforming (or accepted by a concession) is not released yet, and without it either serves; each with its purchase order number, supplier, sales order, the earliest day the supplier promised for a waiting line, and its waiting lines with what is bought, inspected, conforming, conceded, released and may still be released; a subcontract operation is not in it, and a page shorter than its limit that has a next means that more may follow; supplier_id and order_id keep those of one supplier or sales order (?waiting=, ?supplier_id=, ?order_id=, ?after=, ?limit=)", nil, false},
	{"/api/brant/v1/qlt/inspections/{id}", "qlt.inspection.get", "qlt",
		"An inspection: its subject as PUR bound it, result, sampling, standard and report bindings, inspector, disposition and supersession; the caller's access to the subject and the cited sources is re-checked", []string{"id"}, false},
	{"/api/brant/v1/qlt/quality_releases/{id}", "qlt.quality_release.get", "qlt",
		"A quality release: its state now (granted, not_yet_valid, expired or revoked), scope, quantity, validity, the conforming and released quantities it was judged on, and its revocation", []string{"id"}, false},
	{"/api/brant/v1/qlt/subjects/{kind}/{id}/lines/{line_id}", "qlt.inspection_subject.get", "qlt",
		"A subject's quality standing now: what its valid inspections cover and find conforming, what was released (revoked releases included) and what may still be released", []string{"kind", "id", "line_id"}, false},
	{"/api/brant/v1/ref/screening_lists/{id}", "ref.screening_list.get", "ref", "A screening list and the versions the company imported", []string{"id"}, false},
	{"/api/brant/v1/ref/screening_lists/{id}/versions/{version}", "ref.screening_list_version.get", "ref",
		"One imported version of a screening list with its entries", []string{"id", "version"}, false},
	{"/api/brant/v1/ref/country_programme_lists/{id}", "ref.country_programme_list.get", "ref",
		"A country programme list and the versions the company imported", []string{"id"}, false},
	{"/api/brant/v1/ref/country_programme_lists/{id}/versions/{version}", "ref.country_programme_list_version.get", "ref",
		"One imported version of a country programme list with its programmes", []string{"id", "version"}, false},
	{replayPath, "msg.dead_letter.replay", "msg",
		"Republish a dead letter with its original event ID (human holding dead_letter.replay; an AI actor is refused at the transport before the replayer runs; enabled with -replay-sink or -replay-dispatch)", []string{"source", "event_id"}, true},
}

// readTextQuery names the string query parameters of a read, each with the values it takes when they are a closed set.
var readTextQuery = map[string][]struct {
	name     string
	required bool
	values   []string
}{
	"/api/brant/v1/trd/quotes/{id}/goal_readiness": {{"goal", true, []string{trdapi.GoalQuoteReady, trdapi.GoalOrderActive}},
		{"customer_id", false, nil}, {"rfq_id", false, nil}},
	"/api/brant/v1/trd/rfqs/{id}/price_proposal": {{"currency", true, nil}, {"pricing_policy_id", true, nil}, {"cost_snapshot_id", false, nil},
		{"cost_snapshot_result_hash", false, nil}, {"customer_id", false, nil}},
	"/api/brant/v1/trd/orders/{id}/check": {{"review_id", false, nil}},
	cnxCertificates + "/{id}/applicability": {{"target_kind", true, []string{cnxapi.TargetShipment, cnxapi.TargetExportLot}},
		{"target_id", true, nil}},
	// The version of a country programme list, and the instant the parties whose screening is due are judged at (a UTC
	// timestamp; now by default).
	"/api/brant/v1/cnx/programme_lists/{id}/trade_compliance": {{"version", false, nil}},
	"/api/brant/v1/pty/screenings/due":                        {{"at", false, nil}},
	// The exchange rate revision a forward exchange contract is compared with (S8-01), with reference_rate_revision.
	stlForwards + "/{id}": {{"reference_rate_id", false, nil}},
	// The agreement whose prices are asked, or the internal order whose next version is (S8-02).
	icoPlacement: {{"agreement_id", false, nil}, {"internal_order_id", false, nil}},
}

// readRequiredQuery names the required positive integer query parameters of a read.
var readRequiredQuery = map[string][]string{
	"/api/brant/v1/trd/rfqs/{id}/price_proposal": {"pricing_policy_revision"},
}

// readQuery names the optional integer query parameters of a read.
var readQuery = map[string][]string{
	"/api/brant/v1/trd/quotes/{id}/goal_readiness": {"goal_version", "business_revision"},
	"/api/brant/v1/trd/quotes/{id}/ready":          {"business_revision"},
	"/api/brant/v1/trd/quotes/{id}/history":        {"after", "limit"},
	"/api/brant/v1/trd/quotes/{id}/approvals":      {"after", "limit"},
	"/api/brant/v1/trd/quotes/{id}/documents":      {"after", "limit"},
	"/api/brant/v1/trd/quotes/{id}/commits":        {"after", "limit"},
	"/api/brant/v1/trd/quotes/{id}/outbox":         {"after", "limit"},
	mailDocuments:                                  {"object_revision"},
	// A revision of the screening_regulation (0 or absent: every revision).
	"/api/brant/v1/cnx/regulations/{id}/trade_compliance": {"revision"},
	stlForwards + "/{id}": {"reference_rate_revision"},
}

// ref is a response whose body is the component name.
func ref(name, desc string) map[string]any {
	return map[string]any{"description": desc, "content": map[string]any{"application/json": map[string]any{"schema": map[string]any{"$ref": "#/components/schemas/" + name}}}}
}

func commandResponses() map[string]any {
	out := readResponses()
	out["200"] = ref("Receipt", "Committed, or the stored result of the same idempotency key (replayed: true).")
	out["400"] = ref("Rejection", "UNSUPPORTED_CONTRACT")
	out["409"] = ref("Rejection", "VERSION_CONFLICT, IDEMPOTENCY_PAYLOAD_CONFLICT or a context's conflict code")
	out["413"] = ref("Rejection", "REQUEST_TOO_LARGE")
	return out
}

func reconcileResponses() map[string]any {
	out := readResponses()
	out["200"] = map[string]any{"description": "committed (with the stored receipt), payload_conflict (the key committed another request) or not_committed (the caller may send the command again with the same key).",
		"content": map[string]any{"application/json": map[string]any{"schema": map[string]any{"$ref": "#/components/schemas/Reconciliation"}}}}
	out["400"] = commandResponses()["400"]
	out["413"] = commandResponses()["413"]
	return out
}

// readViews are the reads that write a view structure of the transport, whose JSON tags name the
// members. Every read has its answer's structure here, in apiViews, in memberViews or in listRoutes
// (TestEveryReadStatesItsAnswer): the web workbench's types are generated from the document.
var readViews = map[string]reflect.Type{
	"/api/brant/v1/inq/rfqs/{id}":     reflect.TypeFor[rfqJSON](),
	"/api/brant/v1/evd/sources/{id}":  reflect.TypeFor[sourceJSON](),
	"/api/brant/v1/pty/parties/{id}":  reflect.TypeFor[partyJSON](),
	"/api/brant/v1/pty/contacts/{id}": reflect.TypeFor[contactJSON](),
	"/api/brant/v1/cat/skus/{id}":     reflect.TypeFor[skuJSON](),
	// A configuration of any kind: its revisions' data is one of the pol.<kind> components
	// (polConfigData), which the document states in place of the object this type has there.
	polConfigPath:                            reflect.TypeFor[polConfigJSON](),
	"/api/brant/v1/pol/snapshots/{id}":       reflect.TypeFor[snapshotJSON](),
	"/api/brant/v1/evd/sources/{id}/extract": reflect.TypeFor[extractJSON](),
	aiProposals + "/{id}":                    reflect.TypeFor[proposalView](),
	// The bundle is written as its canonical JSON, whose structure the document states in place of the
	// object this type has there.
	aiBundlePath: reflect.TypeFor[bundleView](),
}

// polConfigPath is the read of a configuration and its revisions.
const polConfigPath = "/api/brant/v1/pol/configs/{kind}/{id}"

// polConfigData is the schema of a revision's data in any place the document states one: the closed
// structure of the configuration kind, one of the pol.<kind> components.
func polConfigData() map[string]any {
	types := configDataTypes()
	kinds := make([]string, 0, len(types))
	for k := range types {
		kinds = append(kinds, k)
	}
	sort.Strings(kinds)
	var oneOf []any
	for _, k := range kinds {
		oneOf = append(oneOf, map[string]any{"title": k, "$ref": "#/components/schemas/pol." + k})
	}
	return map[string]any{"description": "The closed structure of the configuration kind named by kind.", "oneOf": oneOf}
}

// apiViews are the reads that write an api structure through okView: its tagged form with "ok".
var apiViews = map[string]reflect.Type{
	ownPermissions:                                                         reflect.TypeFor[ownPermissionsView](),
	accountNames:                                                           reflect.TypeFor[accountNamesView](),
	"/api/brant/v1/evd/files/{id}":                                         reflect.TypeFor[evdapi.FileView](),
	"/api/brant/v1/trd/quotes/{id}":                                        reflect.TypeFor[trdapi.QuoteView](),
	"/api/brant/v1/trd/quotes/{id}/ready":                                  reflect.TypeFor[trdapi.QuoteReadiness](),
	"/api/brant/v1/trd/quotes/{id}/history":                                reflect.TypeFor[trdapi.QuoteHistoryPage](),
	"/api/brant/v1/trd/quotes/{id}/approvals":                              reflect.TypeFor[trdapi.ApprovalHistoryPage](),
	"/api/brant/v1/trd/quotes/{id}/approvals/{approval_id}/check":          reflect.TypeFor[trdapi.ApprovalCheck](),
	"/api/brant/v1/trd/customer_responses/{id}":                            reflect.TypeFor[trdapi.CustomerResponseView](),
	"/api/brant/v1/trd/acceptances/{id}":                                   reflect.TypeFor[trdapi.AcceptanceView](),
	"/api/brant/v1/trd/orders/{id}":                                        reflect.TypeFor[trdapi.OrderView](),
	"/api/brant/v1/trd/orders/{id}/check":                                  reflect.TypeFor[trdapi.OrderCheck](),
	"/api/brant/v1/trd/orders/{id}/snapshot":                               reflect.TypeFor[trdapi.OrderSnapshotFact](),
	"/api/brant/v1/sup/supplier_rfqs/{id}":                                 reflect.TypeFor[supapi.SupplierRfqView](),
	"/api/brant/v1/sup/supplier_offers/{id}":                               reflect.TypeFor[supapi.ConditionView](),
	"/api/brant/v1/sup/purchase_terms/{id}":                                reflect.TypeFor[supapi.ConditionView](),
	"/api/brant/v1/tsk/tasks/{id}":                                         reflect.TypeFor[tskapi.TaskView](),
	"/api/brant/v1/cnx/trade_compliance_checks/{id}":                       reflect.TypeFor[cnxapi.CheckView](),
	"/api/brant/v1/stl/customers/{id}/credit":                              reflect.TypeFor[stlapi.CustomerCreditView](),
	"/api/brant/v1/stl/credit_reservations/{id}":                           reflect.TypeFor[stlapi.ReservationView](),
	"/api/brant/v1/cst/cost_boms/{id}":                                     reflect.TypeFor[cstapi.CostBOMView](),
	"/api/brant/v1/cst/costing_contexts/{id}":                              reflect.TypeFor[cstapi.ContextView](),
	"/api/brant/v1/cst/cost_scenarios/{id}":                                reflect.TypeFor[cstapi.ScenarioView](),
	"/api/brant/v1/cst/cost_evaluations/{id}":                              reflect.TypeFor[cstapi.EvaluationView](),
	"/api/brant/v1/cst/cost_snapshots/{id}":                                reflect.TypeFor[cstapi.SnapshotView](),
	"/api/brant/v1/cst/cost_snapshots/{id}/adoptability":                   reflect.TypeFor[cstapi.SnapshotQuery](),
	"/api/brant/v1/cat/items/{id}":                                         reflect.TypeFor[catapi.ItemView](),
	"/api/brant/v1/cat/sample_approvals/{id}":                              reflect.TypeFor[catapi.SampleApprovalView](),
	"/api/brant/v1/trd/rfqs/{id}/price_proposal":                           reflect.TypeFor[trdapi.PriceProposal](),
	"/api/brant/v1/ext/plugins":                                            reflect.TypeFor[plugin.PluginList](),
	"/api/brant/v1/pol/document_types":                                     reflect.TypeFor[polapi.DocumentTypeScheme](),
	"/api/brant/v1/pol/number_sequences/{id}/revisions/{revision}/preview": reflect.TypeFor[polapi.NumberPreview](),
	// The reads of MFG, STK and CLM (S7-12 follow-up, ADR-BR-NUM-007).
	mfgSubcontracts + "/{id}":                    reflect.TypeFor[mfgapi.SubcontractView](),
	"/api/brant/v1/mfg/collaboration_plans/{id}": reflect.TypeFor[mfgapi.PlanView](),
	stkMovements + "/{id}":                       reflect.TypeFor[stkapi.MovementDetail](),
	stkBalance:                                   reflect.TypeFor[stkapi.BalanceView](),
	clmClaims + "/{id}":                          reflect.TypeFor[clmapi.ClaimView](),
	// The reads by ID of STL's documents (the workbench's pages 对账结算, 收款与核销 and 费用与应付).
	stlStatements + "/{id}":                    reflect.TypeFor[stlapi.StatementView](),
	stlReceivables + "/{id}":                   reflect.TypeFor[stlapi.BalanceView](),
	stlPayables + "/{id}":                      reflect.TypeFor[stlapi.BalanceView](),
	stlFundRecords + "/{id}":                   reflect.TypeFor[stlapi.FundRecordView](),
	stlCreditNotes + "/{id}":                   reflect.TypeFor[stlapi.CreditNoteView](),
	stlCharges + "/{id}":                       reflect.TypeFor[stlapi.ChargeView](),
	"/api/brant/v1/stl/applications/{id}":      reflect.TypeFor[stlapi.ApplicationView](),
	"/api/brant/v1/stl/order_accounts/{id}":    reflect.TypeFor[stlapi.OrderAccountView](),
	"/api/brant/v1/stl/orders/{id}/settlement": reflect.TypeFor[stlapi.OrderSettlementView](),
	stlOpenings:                                reflect.TypeFor[stlapi.OpeningsView](),
	"/api/brant/v1/stl/opening_balances/{id}":  reflect.TypeFor[stlapi.OpeningView](),
	// A payable adjustment by its ID (stl-read-followups).
	"/api/brant/v1/stl/payable_adjustments/{id}": reflect.TypeFor[stlapi.PayableAdjustmentDetail](),
	// The reads by ID of the pages 客户信用 and 订单损益 (ui-reads-d).
	stlDecisions + "/{id}":                 reflect.TypeFor[stlapi.DecisionView](),
	stlLimitRequests + "/{id}":             reflect.TypeFor[stlapi.LimitRequestDetail](),
	"/api/brant/v1/stl/orders/{id}/result": reflect.TypeFor[stlapi.OrderResultView](),
	stlGLExports + "/{id}":                 reflect.TypeFor[stlapi.GLExportView](),
	stlPolicies + "/{id}":                  reflect.TypeFor[stlapi.InsurancePolicyView](), // S8-01
	stlBuyerLimits + "/{id}":               reflect.TypeFor[stlapi.BuyerLimitView](),
	stlDeclarations + "/{id}":              reflect.TypeFor[stlapi.DeclarationView](),
	stlForwards + "/{id}":                  reflect.TypeFor[stlapi.FXForwardView](),
	stlLetters + "/{id}":                   reflect.TypeFor[stlapi.LetterView](),
	stlPresentations + "/{id}":             reflect.TypeFor[stlapi.PresentationView](),
	stlBankStatements + "/{id}":            reflect.TypeFor[stlapi.BankStatementView](), // S8-03
	// The reads by ID of CNX's page 报关.
	cnxDeclarations + "/{id}": reflect.TypeFor[cnxapi.DeclarationView](),
	cnxBundles + "/{id}":      reflect.TypeFor[cnxapi.BundleView](),
	cnxCertificates + "/{id}": reflect.TypeFor[cnxapi.CertificateView](),
	// The reads by ID of CNX's pages 出口许可 and 退税与进项发票 and the screening reads of PTY the page 贸易合规 shows
	// (owner 2026-12-21).
	cnxLicenses + "/{id}":                             reflect.TypeFor[cnxapi.LicenseView](),
	"/api/brant/v1/cnx/shipments/{id}/export_license": reflect.TypeFor[cnxapi.ShipmentLicenseView](),
	cnxInvoices + "/{id}":                             reflect.TypeFor[cnxapi.InvoiceView](),
	cnxTaxCases + "/{id}":                             reflect.TypeFor[cnxapi.TaxCaseView](),
	cnxTaxOpenings + "/{id}":                          reflect.TypeFor[cnxapi.TaxOpeningView](),
	"/api/brant/v1/pty/parties/{id}/screening":        reflect.TypeFor[ptyapi.ScreeningView](),
	// The reads by ID of purchasing, quality and shipping the pages 采购, 供应商交货, 检验与放行 and 出运
	// are built on (owner 2026-12-15).
	purDrafts + "/{id}":                                      reflect.TypeFor[purapi.DraftView](),
	purCommitments + "/{id}":                                 reflect.TypeFor[purapi.CommitmentView](),
	purCommitments + "/{id}/deliveries":                      reflect.TypeFor[purapi.CommitmentDeliveriesView](),
	"/api/brant/v1/pur/purchase_commitment_changes/{id}":     reflect.TypeFor[purapi.ChangeView](),
	purDeliveries + "/{id}":                                  reflect.TypeFor[purapi.DeliveryView](),
	qltInspections + "/{id}":                                 reflect.TypeFor[qltapi.InspectionView](),
	qltReleases + "/{id}":                                    reflect.TypeFor[qltapi.ReleaseView](),
	"/api/brant/v1/qlt/subjects/{kind}/{id}/lines/{line_id}": reflect.TypeFor[qltapi.SubjectView](),
	fulShipments + "/{id}":                                   reflect.TypeFor[fulapi.ShipmentView](),
	fulShipments + "/{id}/bookings":                          reflect.TypeFor[fulapi.ShipmentBookingsView](),
	fulShipments + "/{id}/commercial_releases":               reflect.TypeFor[fulapi.ShipmentReleases](),
	"/api/brant/v1/ful/commercial_releases/{id}":             reflect.TypeFor[fulapi.ReleaseView](),
	"/api/brant/v1/ful/milestone_plans/{id}":                 reflect.TypeFor[fulapi.MilestonePlanView](),
	"/api/brant/v1/ful/export_lots/{id}":                     reflect.TypeFor[fulapi.ExportLotView](),
	"/api/brant/v1/ful/orders/{id}/fulfilment":               reflect.TypeFor[fulapi.FulfilmentView](),
	// The plan of an order or shipment, the export lots of a shipment and the reviews after an order change (owner 2026-12-22).
	fulOrderPlan:         reflect.TypeFor[fulapi.SubjectPlanView](),
	fulShipmentPlan:      reflect.TypeFor[fulapi.SubjectPlanView](),
	fulShipmentLots:      reflect.TypeFor[fulapi.ShipmentExportLots](),
	fulReview:            reflect.TypeFor[fulapi.ShipmentReviewView](),
	fulOrderReviews:      reflect.TypeFor[fulapi.OrderShipmentReviews](),
	purReviews + "/{id}": reflect.TypeFor[purapi.AllocationReviewView](),
	fulConsolidation:     reflect.TypeFor[fulapi.ConsolidationView](), // S7-05
	// The company's mail, and whether a quotation was mailed (S7-07).
	mailMessages + "/{id}":     reflect.TypeFor[evdapi.MailMessageView](),
	mailMessages + "/{id}/raw": reflect.TypeFor[evdapi.RawMail](),
	outgoingMails + "/{id}":    reflect.TypeFor[evdapi.OutgoingMailView](),
	mailAccounts:               reflect.TypeFor[evdapi.MailAccounts](),
	mailDocuments:              reflect.TypeFor[evdapi.MailDocuments](),
	"/api/brant/v1/trd/quotes/{id}/revisions/{revision}/dispatch_preflight": reflect.TypeFor[trdapi.DispatchPreflight](),
	"/api/brant/v1/trd/quotes/{id}/revisions/{revision}/dispatch_target":    reflect.TypeFor[trdapi.DispatchTarget](),
	// The reads of the page 出运单证 (owner 2026-12-22).
	fulDocumentSets + "/{id}":                                                reflect.TypeFor[fulapi.DocumentSetView](),
	fulDocumentSets + "/{id}/insurance":                                      reflect.TypeFor[fulapi.InsuranceView](),
	fulDocumentSets + "/{id}/documents/{kind}/versions/{version}/{language}": reflect.TypeFor[fulapi.DocumentFile](),
	// The reads that stated no structure until S7-06's second half (owner 2026-12-22).
	aiDelegations + "/{id}":                                                                 reflect.TypeFor[policy.DelegationEntry](),
	aiGrants + "/{id}":                                                                      reflect.TypeFor[approvalgrant.GrantEntry](),
	authAccounts + "/{id}":                                                                  reflect.TypeFor[accounts.Account](),
	"/api/brant/v1/cat/declaration_profiles/{id}":                                           reflect.TypeFor[catapi.DeclarationProfileView](),
	"/api/brant/v1/cat/item_code_mappings/{id}":                                             reflect.TypeFor[catapi.ItemCodeMappingView](),
	"/api/brant/v1/cat/skus/{id}/declaration_profiles":                                      reflect.TypeFor[catapi.DeclarationProfileList](),
	cnxCertificates + "/{id}/applicability":                                                 reflect.TypeFor[cnxapi.CertificateApplicabilityView](),
	"/api/brant/v1/cst/measurements/{id}":                                                   reflect.TypeFor[cstapi.MeasurementView](),
	"/api/brant/v1/cst/source_attestations/{id}":                                            reflect.TypeFor[cstapi.AttestationView](),
	"/api/brant/v1/pty/parties/{id}/trading_profile":                                        reflect.TypeFor[ptyapi.TradingProfileView](),
	"/api/brant/v1/ref/screening_lists/{id}":                                                reflect.TypeFor[refapi.ListView](),
	"/api/brant/v1/ref/screening_lists/{id}/versions/{version}":                             reflect.TypeFor[refapi.ListVersionView](),
	"/api/brant/v1/ref/country_programme_lists/{id}":                                        reflect.TypeFor[refapi.ProgrammeListView](),
	"/api/brant/v1/ref/country_programme_lists/{id}/versions/{version}":                     reflect.TypeFor[refapi.ProgrammeListVersionView](),
	"/api/brant/v1/stl/order_accounts/{id}/payment_plan_reviews":                            reflect.TypeFor[stlapi.PaymentPlanReviewsView](),
	"/api/brant/v1/sup/logistics_offers/{id}":                                               reflect.TypeFor[supapi.ConditionView](),
	"/api/brant/v1/pur/purchase_commitments/{id}/revisions/{revision}/documents/{language}": reflect.TypeFor[purapi.CommitmentDocument](),
	"/api/brant/v1/trd/orders/{id}/revisions/{revision}/documents/{kind}":                   reflect.TypeFor[trdapi.OrderDocument](),
	"/api/brant/v1/trd/quotes/{id}/active":                                                  reflect.TypeFor[trdapi.FormalRevision](),
	"/api/brant/v1/trd/quotes/{id}/commits":                                                 reflect.TypeFor[trdapi.CommitHistoryPage](),
	"/api/brant/v1/trd/quotes/{id}/documents":                                               reflect.TypeFor[trdapi.DocumentHistoryPage](),
	"/api/brant/v1/trd/quotes/{id}/goal_readiness":                                          reflect.TypeFor[trdapi.GoalAssessment](),
	"/api/brant/v1/trd/quotes/{id}/outbox":                                                  reflect.TypeFor[trdapi.OutboxHistoryPage](),
	"/api/brant/v1/trd/quotes/{id}/revisions/{revision}/document":                           reflect.TypeFor[trdapi.FormalDocument](),
	"/api/brant/v1/tsk/actions/{id}":                                                        reflect.TypeFor[tskapi.ActionView](),
	// The reads by ID that came with their lists (S7-06, second half).
	crmLeads + "/{id}":         reflect.TypeFor[crmapi.LeadView](),
	crmOpportunities + "/{id}": reflect.TypeFor[crmapi.OpportunityView](),
	stkReservations + "/{id}":  reflect.TypeFor[stkapi.ReservationView](),

	// Intercompany (S8-02).
	icoCounterparts + "/{id}": reflect.TypeFor[icoapi.CounterpartView](),
	icoAgreements + "/{id}":   reflect.TypeFor[icoapi.AgreementView](),
	icoOrders + "/{id}":       reflect.TypeFor[icoapi.InternalOrderView](),
	icoSettlements + "/{id}":  reflect.TypeFor[icoapi.SettlementView](),
	icoMessages + "/{id}":     reflect.TypeFor[icoapi.MessageView](),
	icoGroupMargins + "/{id}": reflect.TypeFor[icoapi.GroupMarginView](),
	icoOrderMargin:            reflect.TypeFor[icoapi.GroupMarginView](),
	icoPlacement:              reflect.TypeFor[icoapi.PlacementView](),
}

// memberViews are the reads that answer {"ok", "<owner>": "<id>", "<member>": [...]}: the list of
// one task's actions, goal verifications or model calls, or of one order's trade compliance
// checks. tagged says the element is an api structure (written through wire) rather than a view
// structure with its own tags.
var memberViews = map[string]struct {
	owner, member string
	elem          reflect.Type
	tagged        bool
}{
	"/api/brant/v1/tsk/tasks/{id}/actions":           {"task_id", "actions", reflect.TypeFor[tskapi.ActionView](), true},
	"/api/brant/v1/tsk/tasks/{id}/verifications":     {"task_id", "verifications", reflect.TypeFor[tskapi.GoalVerification](), true},
	"/api/brant/v1/ai/tasks/{id}/model_calls":        {"task_id", "calls", reflect.TypeFor[callView](), false},
	aiDelegations + "/{id}/approval_grants":          {"delegation_id", "approval_grants", reflect.TypeFor[approvalgrant.GrantEntry](), true},
	"/api/brant/v1/cnx/orders/{id}/trade_compliance": {"order_id", "checks", reflect.TypeFor[cnxapi.CheckSummary](), true},
	// The commitments and the demand allocation of a sales order, and the changes of a commitment.
	"/api/brant/v1/pur/orders/{id}/commitments": {"order_id", "commitments", reflect.TypeFor[purapi.CommitmentView](), true},
	"/api/brant/v1/pur/orders/{id}/allocations": {"order_id", "allocations", reflect.TypeFor[purapi.AllocationView](), true},
	// The allocation reviews of a sales order after its changes, by order version (owner 2026-12-22).
	"/api/brant/v1/pur/orders/{id}/allocation_reviews": {"order_id", "allocation_reviews", reflect.TypeFor[purapi.AllocationReviewView](), true},
	purCommitments + "/{id}/changes":                   {"commitment_id", "changes", reflect.TypeFor[purapi.ChangeView](), true},
	// The clear conclusions a regulation or a programme list carries, and the parties whose screening is due at an
	// instant (the page 贸易合规, owner 2026-12-21).
	"/api/brant/v1/cnx/regulations/{id}/trade_compliance":     {"regulation_id", "checks", reflect.TypeFor[cnxapi.ClearCheck](), true},
	"/api/brant/v1/cnx/programme_lists/{id}/trade_compliance": {"list_code", "checks", reflect.TypeFor[cnxapi.ClearCheck](), true},
	"/api/brant/v1/pty/screenings/due":                        {"at", "due", reflect.TypeFor[ptyapi.ScreeningDue](), true},
}

// memberOwnerFormats names the format of the owner member of a memberViews read whose owner is not an ID: the instant
// the parties whose screening is due are judged at.
var memberOwnerFormats = map[string]string{"/api/brant/v1/pty/screenings/due": "date-time"}

func memberViewResponses(owner, member string, elem reflect.Type, tagged bool) map[string]any {
	items := schemaOf(elem)
	if tagged {
		items = wireSchemaOf(elem)
	}
	str := map[string]any{"type": "string", "minLength": 1}
	schema := map[string]any{"type": "object", "additionalProperties": false, "required": []string{"ok", owner, member},
		"properties": map[string]any{"ok": map[string]any{"type": "boolean"}, owner: str, member: map[string]any{"type": "array", "items": items}}}
	out := readResponses()
	out["200"] = map[string]any{"description": "The list as the caller may see it; empty when there is nothing.",
		"content": map[string]any{"application/json": map[string]any{"schema": schema}}}
	return out
}

// apiViewResponses are viewResponses for an api structure written through okView.
func apiViewResponses(view reflect.Type) map[string]any {
	schema := wireSchemaOf(view)
	schema["properties"].(map[string]any)["ok"] = map[string]any{"type": "boolean"}
	schema["required"] = []string{"ok"}
	out := readResponses()
	out["200"] = map[string]any{"description": "The object as the caller may see it.",
		"content": map[string]any{"application/json": map[string]any{"schema": schema}}}
	return out
}

// viewResponses are the responses of a read by ID whose view has a schema. Members with no value
// are omitted, so only "ok" is required.
func viewResponses(view reflect.Type) map[string]any {
	schema := schemaOf(view)
	schema["required"] = []string{"ok"}
	out := readResponses()
	out["200"] = map[string]any{"description": "The object as the caller may see it.",
		"content": map[string]any{"application/json": map[string]any{"schema": schema}}}
	return out
}

// listResponses are a list read's responses: the page as it is written (okView), so the 200
// response has a schema. Members with no value are omitted; an empty page is {"ok": true}.
func listResponses(page reflect.Type) map[string]any {
	schema := wireSchemaOf(page)
	schema["properties"].(map[string]any)["ok"] = map[string]any{"type": "boolean"}
	schema["required"] = []string{"ok"}
	out := readResponses()
	delete(out, "404")
	out["200"] = map[string]any{"description": "A page of the objects the caller sees; next is absent on the last page.",
		"content": map[string]any{"application/json": map[string]any{"schema": schema}}}
	return out
}

// fileResponses are the responses of a read that answers a file's bytes, of one of mediaTypes, in place of a view.
func fileResponses(mediaTypes ...string) map[string]any {
	header := func(desc string, schema map[string]any) map[string]any {
		return map[string]any{"description": desc, "required": true, "schema": schema}
	}
	content := map[string]any{}
	for _, t := range mediaTypes {
		content[t] = map[string]any{"schema": map[string]any{"type": "string", "format": "binary"}}
	}
	out := readResponses()
	out["200"] = map[string]any{"description": "The bytes of the file.", "content": content, "headers": map[string]any{
		"Content-Disposition": header("attachment, with the file's name", map[string]any{"type": "string"}),
		"X-Content-SHA256":    header("The SHA-256 of the bytes, in hexadecimal", map[string]any{"type": "string", "pattern": "^[0-9a-f]{64}$"})}}
	return out
}

func readResponses() map[string]any {
	return map[string]any{
		"200": map[string]any{"description": "The object as the caller may see it."},
		"401": ref("Rejection", "UNAUTHENTICATED: no valid bearer token"),
		"403": ref("Rejection", "PERMISSION_DENIED"),
		"404": ref("Rejection", "NOT_FOUND: missing or outside the caller's data scope"),
		"422": ref("Rejection", "SCHEMA_INVALID or a business rejection"),
		"503": ref("TransportError", "UNAVAILABLE or COMMIT_UNCERTAIN: reconcile the command, or replay it with the same idempotency key"),
	}
}

// replayResponses are the answers of the replay of a dead letter.
func replayResponses() map[string]any {
	schema := schemaOf(reflect.TypeFor[replayView]())
	schema["required"] = slices.Sorted(maps.Keys(schema["properties"].(map[string]any)))
	out := readResponses()
	out["200"] = map[string]any{"description": "The event went out again as it was, with its original event ID, and was taken. attempts counts the replays of this letter, this one included.",
		"content": map[string]any{"application/json": map[string]any{"schema": schema}}}
	out["404"] = ref("Rejection", "NOT_FOUND: at /event_id the caller's company has no such dead letter; at / this server replays none, as it was started without -replay-sink and -replay-dispatch")
	out["422"] = ref("Rejection", "INVALID_STATE at /event_id: the letter was replayed before")
	out["502"] = ref("TransportError", "REPLAY_FAILED: the event was not taken, or not by everyone who should. The letter stays where it is, with one attempt more, and can be replayed again: whoever took the event knows it by its ID")
	out["503"] = ref("TransportError", "UNAVAILABLE or COMMIT_UNCERTAIN: the event may have gone out. One the list shows as replayed did; another replay of one that is still dead harms nothing")
	return out
}

// wireSchemaOf describes an api structure as a read writes it (wire): its tagged form, in which a
// member with no value is absent. A structure that is a member by value is the exception: it is
// written even when it holds nothing ("verified_by": {} before a verification), so the schema
// requires no member of it. An element of a list and a member behind a pointer are absent when
// they hold nothing, and keep their required "id".
func wireSchemaOf(t reflect.Type) map[string]any { return schemaFor(taggedType(t), true) }

// schemaOf describes a request or response structure as JSON Schema.
func schemaOf(t reflect.Type) map[string]any { return schemaFor(t, false) }

// schemaFor is schemaOf; written says the structure is one a read writes (wireSchemaOf).
func schemaFor(t reflect.Type, written bool) map[string]any {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	switch {
	case t == reflect.TypeFor[json.RawMessage]():
		return map[string]any{"type": "object"}
	case t == reflect.TypeFor[time.Time]():
		return map[string]any{"type": "string", "format": "date-time"}
	}
	switch t.Kind() {
	case reflect.String:
		return map[string]any{"type": "string", "minLength": 1}
	case reflect.Bool:
		return map[string]any{"type": "boolean"}
	case reflect.Int, reflect.Int32, reflect.Int64, reflect.Uint32:
		return map[string]any{"type": "integer"}
	case reflect.Slice:
		if t.Elem().Kind() == reflect.Uint8 {
			// Bytes are written as Base64 text (encoding/json).
			return map[string]any{"type": "string", "minLength": 1, "contentEncoding": "base64"}
		}
		return map[string]any{"type": "array", "items": schemaFor(t.Elem(), written)}
	case reflect.Struct:
		props := map[string]any{}
		var required []string
		for f := range t.Fields() {
			name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
			if embedded := embeddedStruct(f); embedded != nil && name == "" {
				// An embedded structure's members are written inline, as encoding/json writes them (a fund
				// record's FundRecordRef in its view). No member of it has the name of another member of t
				// (TestResponseSchemasDescribeWhatIsWritten).
				inner := schemaFor(embedded, written)
				maps.Copy(props, inner["properties"].(map[string]any))
				if r, ok := inner["required"].([]string); ok {
					required = append(required, r...)
				}
				continue
			}
			if name == "" || name == "-" || !f.IsExported() {
				continue
			}
			props[name] = schemaFor(f.Type, written)
			if values := f.Tag.Get("enum"); values != "" {
				// A text member of a closed set (`enum:"a,b"` on the api structure) states the set, and so does each
				// element of a list of them.
				text := props[name].(map[string]any)
				if text["type"] == "array" {
					text = text["items"].(map[string]any)
				}
				if text["type"] == "string" {
					text["enum"] = strings.Split(values, ",")
				}
			}
			if written && f.Type.Kind() == reflect.Struct {
				delete(props[name].(map[string]any), "required")
			}
			if name == "id" || (name == "expected_version" && f.Type.Kind() == reflect.Pointer) {
				required = append(required, name)
			}
		}
		out := map[string]any{"type": "object", "additionalProperties": false, "properties": props}
		if required != nil {
			out["required"] = required
		}
		return out
	}
	return map[string]any{}
}

// embeddedStruct is the structure f embeds by value, nil when f is not one. Only that embedding is described: an
// embedded pointer writes nothing when it is nil, an embedded named scalar is written under its type's name, and an
// embedded time encodes itself; no view may hold one of those (TestResponseSchemasDescribeWhatIsWritten).
func embeddedStruct(f reflect.StructField) reflect.Type {
	if !f.Anonymous || f.Type.Kind() != reflect.Struct || f.Type == reflect.TypeFor[time.Time]() {
		return nil
	}
	return f.Type
}

// neverWritten names, for a read whose view is a structure other reads share, the members of that structure this
// read never writes: a receivable has no payable adjustment and no purchase invoice, a payable no order of its own
// and no payment stage on its installment, a credit note's sources are shipment lines and never a delivery. The
// read's 200 schema is its view's without them, so a client is not told of a member it will never be sent; the
// written JSON is the view's, unchanged. A member is listed here only when the structure's own rules make it
// impossible in this place — the conformance tests would refuse it if it were written (the schemas are closed).
// A path names a member of the view; "[]" follows a list.
var neverWritten = map[string][]string{
	stlReceivables + "/{id}": {"adjustments", "invoices"},
	stlPayables + "/{id}":    {"order_id", "installments[].stage_id", "installments[].trigger", "installments[].release_control"},
	stlCreditNotes + "/{id}": {"sources[].delivery_id"},
	stlStatements + "/{id}":  {"credit_notes[].sources[].delivery_id"},
	"/api/brant/v1/stl/orders/{id}/settlement": {"receivables[].adjustments", "receivables[].invoices", "payables[].order_id",
		"payables[].installments[].stage_id", "payables[].installments[].trigger", "payables[].installments[].release_control"},
	// An opening statement binds no order and takes no formal number.
	stlOpenings: {"items[].balance.number", "items[].balance.order_id"},
	"/api/brant/v1/stl/opening_balances/{id}": {"balance.number", "balance.order_id"},
	// The buyer of a purchase invoice is the company's entity, named and taxed as printed, never a PTY party; a verified
	// value comes from the verification, which reads no file (the import does).
	// Only a commercial invoice or a packing list is rendered: the document of a rendition is never the record of an
	// external one. The policy a set stands on is its draft or its issued one.
	fulDocumentSets + "/{id}/documents/{kind}/versions/{version}/{language}": {"document.bill_of_lading", "document.certificate",
		"document.file_id", "document.file_sha256", "document.file_mime_type"},
	fulDocumentSets + "/{id}/insurance": {"current.superseded_at"},
	cnxInvoices + "/{id}":               {"candidate.buyer.party_id", "verified.buyer.party_id", "differences[].verified_source.file_id"},
}

// leaveOut takes the member path names out of schema, and reports whether the schema named it.
func leaveOut(schema map[string]any, path string) bool {
	name, rest, nested := strings.Cut(path, ".")
	list := strings.HasSuffix(name, "[]")
	name = strings.TrimSuffix(name, "[]")
	props, _ := schema["properties"].(map[string]any)
	member, ok := props[name].(map[string]any)
	if !ok {
		return false
	}
	if list {
		if member, ok = member["items"].(map[string]any); !ok {
			return false
		}
	}
	if nested {
		return leaveOut(member, rest)
	}
	if list {
		return false // a path ends at a member, not at a list's elements
	}
	delete(props, name)
	return true
}

func bytesText(n int) string {
	if n%(1<<20) == 0 {
		return strconv.Itoa(n>>20) + " MiB"
	}
	return strconv.Itoa(n) + " bytes"
}
