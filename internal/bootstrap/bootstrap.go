// Package bootstrap is Brant's composition root. It owns the connection pool and gives every
// bounded context, and the Outbox relay, an IDP-Bento-Go transaction owner of its own (rule T1). A
// call from one context into another inside a transaction then fails with
// application.ErrTransactionConflict instead of silently joining that transaction.
//
// It is the only package that may import every other internal package; process entry points under
// cmd/ reach Brant code through it.
package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"go.idp.xyz/idp-bento-go/eventing"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	bentooutbox "go.idp.xyz/idp-bento-go/postgres/outbox"
	"go.idp.xyz/idp-brant/internal/ai"
	"go.idp.xyz/idp-brant/internal/ai/ingest"
	"go.idp.xyz/idp-brant/internal/contexts/cat"
	"go.idp.xyz/idp-brant/internal/contexts/clm"
	clmapi "go.idp.xyz/idp-brant/internal/contexts/clm/api"
	"go.idp.xyz/idp-brant/internal/contexts/cnx"
	cnxapi "go.idp.xyz/idp-brant/internal/contexts/cnx/api"
	"go.idp.xyz/idp-brant/internal/contexts/crm"
	"go.idp.xyz/idp-brant/internal/contexts/cst"
	"go.idp.xyz/idp-brant/internal/contexts/evd"
	"go.idp.xyz/idp-brant/internal/contexts/ful"
	fulapi "go.idp.xyz/idp-brant/internal/contexts/ful/api"
	"go.idp.xyz/idp-brant/internal/contexts/ico"
	"go.idp.xyz/idp-brant/internal/contexts/inq"
	"go.idp.xyz/idp-brant/internal/contexts/mfg"
	"go.idp.xyz/idp-brant/internal/contexts/pol"
	"go.idp.xyz/idp-brant/internal/contexts/pty"
	"go.idp.xyz/idp-brant/internal/contexts/pur"
	"go.idp.xyz/idp-brant/internal/contexts/qlt"
	"go.idp.xyz/idp-brant/internal/contexts/stk"
	"go.idp.xyz/idp-brant/internal/contexts/stl"
	"go.idp.xyz/idp-brant/internal/contexts/sup"
	"go.idp.xyz/idp-brant/internal/contexts/trd"
	"go.idp.xyz/idp-brant/internal/contexts/tsk"
	"go.idp.xyz/idp-brant/internal/foundation/accounts"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/foundation/bento"
	"go.idp.xyz/idp-brant/internal/foundation/database"
	"go.idp.xyz/idp-brant/internal/foundation/identity/oidc"
	"go.idp.xyz/idp-brant/internal/foundation/messaging"
	"go.idp.xyz/idp-brant/internal/foundation/plugin"
	"go.idp.xyz/idp-brant/internal/kernel"
	"go.idp.xyz/idp-brant/internal/plugins/apparel"
	"go.idp.xyz/idp-brant/internal/reference"
	"go.idp.xyz/idp-brant/internal/transport/httpapi"
)

// Config is what every Brant process needs to reach PostgreSQL.
type Config struct {
	PostgresDSN string
	BentoSchema string // empty means bentopg.DefaultSchema
	// Connections is how many connections the process needs at the same time. The pool gets at least
	// that many unless the DSN states pool_max_conns; a DSN that states fewer is refused.
	Connections int
}

// PlatformConfig is how a process composes optional contexts. The zero value composes every
// context, including CRM. DisableCRM leaves CRM unconstructed (S6-D04, BC-AT24): INQ's
// opportunity lookup stays nil and the HTTP transport does not register CRM.
type PlatformConfig struct {
	DisableCRM bool
}

// Platform holds the connection pool that all transaction owners share.
type Platform struct {
	pool     *pgxpool.Pool
	schema   string
	verifier *oidc.Verifier
}

// Open connects as the application role, refuses servers other than PostgreSQL 16 and privileged
// roles, and checks the Bento schema.
func Open(ctx context.Context, cfg Config) (*Platform, error) {
	if cfg.PostgresDSN == "" {
		return nil, errors.New("bootstrap: PostgreSQL DSN is required")
	}
	schema := cfg.BentoSchema
	if schema == "" {
		schema = bentopg.DefaultSchema
	}
	pool, err := database.OpenSized(ctx, cfg.PostgresDSN, cfg.Connections)
	if err != nil {
		return nil, err
	}
	p := &Platform{pool: pool, schema: schema}
	db, err := p.newDB()
	if err == nil {
		err = db.CheckSchema(ctx)
	}
	if err != nil {
		pool.Close()
		return nil, err
	}
	return p, nil
}

// Close releases the connection pool.
func (p *Platform) Close() { p.pool.Close() }

// RelayConfig configures the Outbox relay that publishes to an HTTP sink or to Publisher.
type RelayConfig struct {
	SinkURL string
	// Publisher receives each event instead of an HTTP sink, such as the Dispatcher of the composed
	// contexts (brant-worker -dispatch); SinkURL is empty then.
	Publisher      eventing.Publisher
	Batch          int
	Lanes          int // deliveries published at the same time (messaging.Relay.Run); 0 means 1
	LeaseFor       time.Duration
	PublishTimeout time.Duration
	MaxAttempts    uint32
	MaxFailures    uint32
	RetryBase      time.Duration
	RetryMax       time.Duration
	IdleWait       time.Duration
	Logger         *slog.Logger
	// Alerter is told about each dead letter; nil logs it at ERROR on Logger.
	Alerter messaging.Alerter
	// Critical marks revocation, repudiation and risk event types; nil means
	// messaging.CriticalEventType.
	Critical func(eventing.EventType) bool
	// Metrics counts the relay's deliveries, latency, failures and dead letters (S5R-D07); nil
	// counts nothing. See NewRelayMetrics.
	Metrics *messaging.RelayMetrics
}

// Relay assembles the Outbox relay on a transaction owner of its own. The dead letters share it,
// so an abandonment and its dead letter commit together.
func (p *Platform) Relay(cfg RelayConfig) (messaging.Relay, error) {
	publisher, err := publisherFor(cfg.SinkURL, cfg.Publisher)
	if err != nil {
		return messaging.Relay{}, err
	}
	db, err := p.newDB()
	if err != nil {
		return messaging.Relay{}, err
	}
	store, err := bentooutbox.NewStore(db)
	if err != nil {
		return messaging.Relay{}, err
	}
	return messaging.Relay{
		Outbox: store, DeadLetters: messaging.DeadLetterStore{DB: db}, Alerter: cfg.Alerter, Critical: cfg.Critical,
		Publisher: publisher, Clock: bento.SystemClock{},
		Batch: cfg.Batch, Lanes: cfg.Lanes, LeaseFor: cfg.LeaseFor, PublishTimeout: cfg.PublishTimeout,
		MaxAttempts: cfg.MaxAttempts, MaxFailures: cfg.MaxFailures,
		RetryBase: cfg.RetryBase, RetryMax: cfg.RetryMax, IdleWait: cfg.IdleWait, Logger: cfg.Logger, Metrics: cfg.Metrics,
	}, nil
}

// ReplayConfig configures the replay of dead letters to the relay's HTTP sink or to Publisher.
type ReplayConfig struct {
	SinkURL string
	// Publisher receives replayed events instead of an HTTP sink, such as the Dispatcher of the
	// composed contexts; SinkURL is empty then.
	Publisher      eventing.Publisher
	PublishTimeout time.Duration
}

// Replayer assembles dead-letter replay on a transaction owner of its own. Its caller puts the
// verified Principal of the operator in the context of each Replay.
func (p *Platform) Replayer(cfg ReplayConfig) (messaging.Replayer, error) {
	if cfg.PublishTimeout <= 0 {
		return messaging.Replayer{}, errors.New("bootstrap: replay needs a publish timeout")
	}
	publisher, err := publisherFor(cfg.SinkURL, cfg.Publisher)
	if err != nil {
		return messaging.Replayer{}, err
	}
	db, err := p.newDB()
	if err != nil {
		return messaging.Replayer{}, err
	}
	return messaging.Replayer{
		DB: db, Publisher: publisher, Clock: bento.SystemClock{}, PublishTimeout: cfg.PublishTimeout,
	}, nil
}

// newDB creates a new transaction owner on the shared pool.
func (p *Platform) newDB() (*bentopg.DB, error) {
	return bentopg.NewDB(p.pool, bentopg.WithSchema(p.schema))
}

// Contexts are the bounded contexts of a process and its reference data, each on a transaction
// owner of its own.
type Contexts struct {
	REF *reference.Module // screening lists; not a bounded context
	EVD *evd.Module
	PTY *pty.Module
	CAT *cat.Module
	POL *pol.Module
	INQ *inq.Module
	CRM *crm.Module // nil when PlatformConfig.DisableCRM
	SUP *sup.Module
	CST *cst.Module
	TRD *trd.Module
	PUR *pur.Module
	STK *stk.Module
	MFG *mfg.Module
	QLT *qlt.Module
	STL *stl.Module
	CNX *cnx.Module
	FUL *ful.Module
	CLM *clm.Module
	ICO *ico.Module
	TSK *tsk.Module
	AI  *ai.Layer      // internal/ai: not a bounded context (ADR-BR-003)
	EXT *plugin.Module // industry plugin platform; not a bounded context (ADR-BR-EXT-001)
	// Plugins is the registry of the industry plugins compiled into this process (S7-03): the
	// apparel implementation, with apparel.crm.bridge among its bridges only when CRM is composed.
	Plugins *plugin.Registry
}

// Contexts wires reference data and every bounded context, upstream first, with CRM enabled.
// Call it once per process.
func (p *Platform) Contexts() (*Contexts, error) {
	return p.ContextsWithOptions(PlatformConfig{})
}

// ContextsWithOptions is Contexts with the optional packages PlatformConfig names. DisableCRM
// skips CRM and leaves INQ without an opportunity lookup.
func (p *Platform) ContextsWithOptions(opt PlatformConfig) (*Contexts, error) {
	var c Contexts
	db, err := p.newDB()
	if err == nil {
		c.REF, err = reference.New(db)
	}
	if err == nil {
		db, err = p.newDB()
	}
	if err == nil {
		// EVD reads file_extract sources with the AI layer's extractor under Q01.upload.v0.1 (S4 B4).
		// Its consumer evd.formal_files reads TRD's formal documents (R65, S4 C4); TRD is composed
		// later (it reads EVD, R16), so its read is bound when an event arrives (D-2).
		c.EVD, err = evd.New(db, evd.WithExtractor(ingest.EVD{Profile: ingest.Q01Upload}),
			evd.WithFormalDocuments(func() evd.FormalDocuments {
				if c.TRD == nil {
					return nil
				}
				return c.TRD
			}),
			// R96: evd.formal_files also reads FUL's shipment documents. Mail (S7-07) asks PTY, POL, TRD and FUL.
			evd.WithShipmentDocuments(func() evd.ShipmentDocuments {
				if c.FUL == nil {
					return nil
				}
				return c.FUL
			}), evd.WithMail(c.mailUpstream))
	}
	if err == nil {
		db, err = p.newDB()
	}
	if err == nil {
		c.POL, err = pol.New(db, c.EVD)
	}
	if err == nil {
		db, err = p.newDB()
	}
	if err == nil {
		c.PTY, err = pty.New(db, c.EVD, c.POL, c.REF)
	}
	if err == nil {
		db, err = p.newDB()
	}
	if err == nil {
		c.CAT, err = cat.New(db, c.EVD)
	}
	if err == nil && !opt.DisableCRM {
		db, err = p.newDB()
		if err == nil {
			c.CRM, err = crm.New(db)
		}
	}
	if err == nil {
		// The industry plugins (S7-03), loaded once CRM is or is not composed and before the contexts
		// that take an extension point: industry.apparel with its cost provider and quote validator.
		// apparel.crm.bridge is loaded only with CRM and nothing requires it (design 1.3).
		var opt apparel.Options
		if c.CRM != nil {
			opt.CRM = c.CRM
		}
		c.Plugins = plugin.NewRegistry()
		err = c.Plugins.Register(apparel.New(opt))
	}
	// The registration is the one place the apparel extension points come from: CST and TRD take the
	// registry, QLT and FUL the validator of their own extension point.
	var apparelPlugin plugin.Registration
	if err == nil {
		apparelPlugin, _ = c.Plugins.Get(plugin.ApparelPluginID)
	}
	if err == nil {
		db, err = p.newDB()
	}
	if err == nil {
		c.INQ, err = inq.New(db, c.EVD, c.PTY, c.CAT, c.POL)
		if err == nil && c.CRM != nil {
			c.INQ.SetOpportunityLookup(c.CRM)
		}
	}
	if err == nil {
		db, err = p.newDB()
	}
	if err == nil {
		c.SUP, err = sup.New(db, sup.Upstream{Sources: c.EVD, Parties: c.PTY, Skus: c.CAT, Rfqs: c.INQ, Configs: c.POL, Numbers: c.POL})
	}
	if err == nil {
		db, err = p.newDB()
	}
	if err == nil {
		c.CST, err = cst.New(db, c.EVD, c.INQ, c.CAT, c.POL, c.SUP)
		if err == nil {
			// cost.estimate.v1: the cost provider of an RFQ's document profile, and CAT's style cells.
			c.CST.UsePlugins(c.Plugins, c.CAT)
		}
	}
	if err == nil {
		db, err = p.newDB()
	}
	if err == nil {
		// STL's CreditGuard v1 (R57) and CNX's TradeComplianceGuard v1 (R58) are guard functions TRD
		// runs with its own executor: TRD is composed before STL and CNX, which read its orders.
		c.TRD, err = trd.New(db, trd.Upstream{Sources: c.EVD, Parties: c.PTY, Profiles: c.PTY, Skus: c.CAT, Configs: c.POL, Numbers: c.POL, NumberChecks: c.POL,
			Rfqs: c.INQ, Snapshots: c.CST, Contexts: c.CST, Prices: c.POL, Credit: trd.STLCreditGuard(), TradeCompliance: trd.CNXTradeComplianceGuard(),
			Shipments: trd.FULShipmentFacts(), Commitments: trd.PURDownstreamCommitments(), Mail: c.EVD})
		if err == nil {
			// quote.validate.v1: the quote validator of a quote's document profile, and CAT's style cells.
			c.TRD.UsePlugins(c.Plugins, c.CAT)
		}
	}
	if err == nil {
		db, err = p.newDB()
	}
	if err == nil {
		c.PUR, err = pur.New(db, pur.Upstream{Orders: pur.TRDOrders(c.TRD), Profiles: pur.TRDProfiles(), Supply: c.SUP, Snapshots: c.CST, Parties: c.PTY, Configs: c.POL,
			Numbers: c.POL, Skus: c.CAT, Codes: c.CAT, Sources: c.EVD})
	}
	if err == nil {
		db, err = p.newDB()
	}
	if err == nil {
		// STK (S6-01) after PUR: stock.receive reads ReceiptRequest v1 (R28) before its transaction.
		// The company switch defaults to off, so existing flows do not post stock.
		// S7-12: POL numbers goods receipts, issues and adjustments as they are recorded (NumberIssue v1, R92).
		c.STK, err = stk.New(db, c.CAT, c.PUR, c.POL)
	}
	if err == nil {
		db, err = p.newDB()
	}
	if err == nil {
		// PUR's InspectionSubject v1 (R24) answers commitment lines. MFG is composed next, so the
		// subcontract-operation kind (R25) is bound after mfg.New. FUL's ReleaseConsumption v1 (R79)
		// is a SQL function QLT's revocation reads; FUL is composed later (S5R-D18).
		factory := qlt.NewFactorySlot()
		c.QLT, err = qlt.New(db, qlt.Upstream{Subjects: qlt.JoinedSubjects(qlt.PURSubjects(c.PUR), factory), Sources: c.EVD,
			Agencies: qlt.PTYAgencies(c.PTY), Consumption: qlt.FULReleaseConsumption(), Work: qlt.PURSubjectWork(c.PUR),
			// S7-03: apparel inspections read the style cell from CAT and are judged by the apparel
			// plugin's inspection.validate.v1.
			Items: qltItems{Items: c.CAT}, Inspection: apparelPlugin.Inspection,
			// S7-12: POL numbers an inspection report as it is recorded (NumberIssue v1, R91).
			Numbers: c.POL})
		if err == nil {
			db, err = p.newDB()
		}
		if err == nil {
			// MFG (S6-02) after STK: SubcontractDemand v1 is read from PUR before the subcontract
			// transaction (R23). MaterialHandover v1 is STK's command, called before MFG records the
			// association (R42). The company switch defaults to off. POL numbers a subcontract order
			// as it is issued (NumberIssue v1, R90; S7-12).
			c.MFG, err = mfg.New(db, c.PUR, stkHandover{stock: c.STK}, c.POL)
		}
		if err == nil {
			// S7-03: InspectionSubject v1 states the document profile of the order a subcontract
			// operation serves (TRD's OrderProfile v1), so QLT judges a subcontractor's garments as
			// apparel like a purchase commitment line's.
			c.MFG.UseOrderProfiles(mfgOrderProfiles{})
			factory.Bind(qlt.MFGSubjects(c.MFG))
		}
	}
	if err == nil {
		db, err = p.newDB()
	}
	if err == nil {
		// STL's settlement statements read FUL's shipment lines and PUR's verified deliveries (R30,
		// R31); FUL is composed after STL, so its port is bound to c.FUL by a function (D-2).
		c.STL, err = stl.New(db, stl.Upstream{Orders: stl.TRDOrders(c.TRD), Configs: c.POL, Parties: c.PTY, Sources: c.EVD,
			Shipments: stl.FULShipmentLines(func() fulapi.ShipmentLineLookups {
				if c.FUL == nil {
					return nil
				}
				return c.FUL
			}), Deliveries: stl.PURSettlementSources(c.PUR),
			// CNX's PurchaseInvoiceRef v1 for the invoice_reversed flag and payable adjustments (R55, S5R-D20): CNX is
			// composed after STL, so its lookups are bound when STL asks.
			Invoices: stl.CNXPurchaseInvoices(func() cnxapi.PurchaseInvoiceLookups {
				if c.CNX == nil {
					return nil
				}
				return c.CNX
			}),
			// CLM is composed after STL (R35). STK is already composed (R41).
			Claims: stl.CLMCredits(func() clmapi.CreditLookups {
				if c.CLM == nil {
					return nil
				}
				return c.CLM
			}),
			Stock: c.STK,
			// POL's NumberIssue v1 (R33, S7-12 batch 4): the formal numbers of STL's statements, fund records, credit
			// notes, charges and payable adjustments.
			Numbers:   c.POL,
			Workbooks: workbooks{},
		})
	}
	if err == nil {
		db, err = p.newDB()
	}
	if err == nil {
		// CNX after PUR (S5: QLT, STL, CNX, FUL).
		c.CNX, err = cnx.New(db, cnx.Upstream{Orders: cnx.TRDOrders(c.TRD), Countries: cnx.PTYCountries(c.PTY), Profiles: cnx.CATProfiles(c.CAT),
			Programmes: cnx.REFProgrammes(c.REF), Configs: c.POL, Sources: c.EVD,
			// FUL's shipments and export lots (R36): FUL is composed after CNX, so its lookups are
			// bound when CNX asks (S5 D-2).
			Exports: cnx.FULExports(func() cnx.FULLookups { return c.FUL }, c.POL, cnx.PTYCountries(c.PTY)), Purchases: cnx.PURLines(c.PUR),
			// STL's fund records and credit notes (R38 STL→CNX; CreditNoteRef v1 for CN-AT11, S5 C10).
			Funds: cnx.STLFunds(c.STL), CreditNotes: cnx.STLCreditNotes(c.STL),
			// PTY's customs brokers (R77, ServiceRoleRef v1; S5R-D36).
			Brokers: cnx.PTYBrokers(c.PTY),
			// S7-12: POL numbers an export declaration as its case is confirmed (NumberIssue v1, R50).
			Numbers: c.POL})
	}
	if err == nil {
		db, err = p.newDB()
	}
	if err == nil {
		// FUL last of S5: its commercial release and confirmation call CNX's and STL's guards (C1).
		c.FUL, err = ful.New(db, ful.Upstream{Orders: ful.TRDOrders(c.TRD), Releases: ful.QLTReleases(c.QLT), Deliveries: ful.PURDeliveries(c.PUR),
			Screening: ful.PTYScreening(), Sources: c.EVD, Compliance: ful.CNXCompliance(), Payments: ful.STLPayments(),
			// S5-08: bookings and shipment documents; S5 C5: CNX's certificate results (R56)
			Documents: ful.DocumentPorts(c.POL, c.PTY, c.TRD).WithCertificates(c.CNX),
			Costs:     c.CST,            // S5-16: the costing's insurance component (R78)
			Stock:     c.STK,            // S6-D02: availability before prepare; confirm calls the SQL function
			Credits:   ful.STLCredits(), // S7-03, ADR-BR-EXT-007: credit for what an apparel order ships over
			// S7-03: the apparel plugin's packing.validate.v1 and CAT's style matrix it is given.
			Packing: apparelPlugin.Packing,
			Styles:  fulStyles{Items: c.CAT},
		})
	}
	if err == nil {
		db, err = p.newDB()
	}
	if err == nil {
		// CLM (S6-03) after FUL: it reads ShipmentLineRef v1 before its transaction (R34) and
		// publishes CreditRequest v1 for STL (R35). It calls no guard.
		c.CLM, err = clm.New(db, clm.Upstream{Lines: clm.FULLines(c.FUL), Evidence: clmEvidence{Sources: c.EVD},
			Currency: clmCurrency{Configs: c.POL},
			// S7-12: POL numbers a claim as it is opened (NumberIssue v1, R93).
			Numbers: c.POL})
	}
	if err == nil {
		db, err = p.newDB()
	}
	if err == nil {
		// ICO (S8-02) after the contexts whose documents two companies of a group bind to an internal order (R97–R103).
		c.ICO, err = ico.New(db, ico.Upstream{Parties: c.PTY, Orders: c.TRD, Commitments: c.PUR, Shipments: c.FUL, Figures: c.STL, Rates: c.POL,
			Sources: c.EVD})
	}
	if err == nil {
		db, err = p.newDB()
	}
	if err == nil {
		// TSK (S4) after TRD: it calls TRD's object control (R17) and its GoalReadiness v1 (R18; S4
		// unit B2: goal.verify) before its own transactions, and the ActionReconciliation v1 of the
		// contexts a task step writes (R18, R66–R69; S4 unit B1).
		c.TSK, err = tsk.New(db, tsk.Upstream{Control: tsk.TRDControl(c.TRD), Readiness: tsk.TRDReadiness(c.TRD),
			Reconcilers: tsk.ActionReconciliation(tsk.ActionReconcilers{EVD: c.EVD, INQ: c.INQ, SUP: c.SUP, CST: c.CST, TRD: c.TRD})})
	}
	if err == nil {
		db, err = p.newDB()
	}
	if err == nil {
		// EXT (S7-01) after the contexts whose open documents plugin.disable reads. It is not a
		// bounded context. It shares the registry the contexts take their extension points from, so
		// a company enables exactly the implementation this process runs (S7-03).
		c.EXT, err = plugin.New(db, c.Plugins, plugin.InFlightFunc(func(ctx context.Context, profile plugin.DocumentProfile) (bool, error) {
			if c.INQ != nil {
				if open, err := c.INQ.OpenProfile(ctx, string(profile)); err != nil || open {
					return open, err
				}
			}
			if c.TRD != nil {
				if open, err := c.TRD.OpenProfile(ctx, string(profile)); err != nil || open {
					return open, err
				}
			}
			if c.FUL != nil {
				if open, err := c.FUL.OpenProfile(ctx, string(profile)); err != nil || open {
					return open, err
				}
			}
			if c.TSK != nil {
				return c.TSK.OpenProfile(ctx, string(profile))
			}
			return false, nil
		}))
	}
	if err == nil {
		db, err = p.newDB()
	}
	if err == nil {
		// internal/ai (S4) last: the Q01 capabilities over the contexts' api and the execution entry
		// of task-bound steps over TSK (unit C2, ai.go).
		c.AI, err = newAI(db, &c)
	}
	if err != nil {
		return nil, err
	}
	return &c, nil
}

// Grant is an operator's change to one actor's access in a tenant and company. It is not a user
// command: the identity provider and an administration process own access, and this is the
// out-of-band path they and the local demo use (Python Core.provision).
type Grant struct {
	Scope       kernel.Scope
	Actor       kernel.ActorRef
	Permissions []string
	DataScope   authorization.DataScope // empty keeps the current data scope (own for a new grant)
	Team        string
}

// Provision creates the scope's authority row when it is missing and gives the actor exactly
// g.Permissions and, when set, g.DataScope. It returns the scope's authority epoch after the change.
func (p *Platform) Provision(ctx context.Context, g Grant) (int64, error) {
	db, err := p.newDB()
	if err != nil {
		return 0, err
	}
	var epoch int64
	err = bento.ScopeTransactor{DB: db, Scope: g.Scope}.WithinTransaction(ctx, func(ctx context.Context) error {
		exec, err := db.RequireExecutor(ctx)
		if err != nil {
			return err
		}
		grants, now := authorization.Grants{}, bento.SystemClock{}.Now()
		if err = grants.Provision(ctx, exec, g.Scope); err != nil {
			return err
		}
		if epoch, err = grants.Put(ctx, exec, g.Scope, g.Actor, g.Permissions, now); err != nil {
			return err
		}
		if g.DataScope != "" {
			epoch, err = grants.SetDataScope(ctx, exec, g.Scope, g.Actor.ID, g.DataScope, g.Team, now)
		}
		return err
	})
	return epoch, err
}

// ProvisionActor is Provision from plain operator input, for cmd/brant-admin.
func (p *Platform) ProvisionActor(ctx context.Context, tenant, company, actorID, kind string, permissions []string, dataScope, team string) (int64, error) {
	scope, err := kernel.NewScope(tenant, company)
	if err != nil {
		return 0, err
	}
	actor, err := kernel.NewActorRef(kernel.ActorKind(kind), actorID)
	if err != nil {
		return 0, err
	}
	if dataScope != "" && !authorization.DataScope(dataScope).Valid() {
		return 0, fmt.Errorf("bootstrap: data scope %q is not own, team or company", dataScope)
	}
	if permissions == nil {
		permissions = []string{}
	}
	return p.Provision(ctx, Grant{Scope: scope, Actor: actor, Permissions: permissions, DataScope: authorization.DataScope(dataScope), Team: team})
}

// ClaimNames are the claims of an access token that say who calls, as the identity provider names
// them; an empty name is the default of oidc.Config (sub, brant_tenant, brant_company,
// brant_actor_kind). Whatever claim names the actor must be unique, never given to a second person,
// and written only by the provider's administrators.
type ClaimNames struct {
	Actor     string
	Tenant    string
	Company   string
	ActorKind string
}

// APIConfig configures the HTTP API process: the OIDC issuer whose access tokens it accepts.
type APIConfig struct {
	Issuer            string
	Audience          string
	JWKSURL           string   // empty discovers it from the issuer
	TokenTypes        []string // accepted "typ" header values; empty means "at+jwt" (RFC 9068)
	Claims            ClaimNames
	AllowInsecureHTTP bool // http:// issuer on a loopback host, for local tests only
	// ReplaySinkURL enables dead-letter replay over the API (ADR-BR-015): the HTTP sink that
	// receives replayed envelopes, normally the relay's sink. Empty leaves the route out.
	ReplaySinkURL string
	// ReplayDispatch enables the replay route with in-process dispatch to the subscriptions of the
	// composed contexts instead of a sink, for deployments whose worker runs -dispatch.
	ReplayDispatch       bool
	ReplayPublishTimeout time.Duration
	Logger               *slog.Logger
	// DisableCRM composes the API without CRM (BC-AT24). The zero value leaves CRM on.
	DisableCRM bool
	// Metrics counts the requests (NewAPIMetrics); nil counts nothing.
	Metrics *httpapi.Metrics
}

// API wires every context behind the HTTP transport with an OIDC verifier. It makes no network
// request; keys load on first use, or earlier through VerifyIssuer.
func (p *Platform) API(cfg APIConfig) (http.Handler, error) {
	verifier, err := oidc.New(oidc.Config{Issuer: cfg.Issuer, Audience: cfg.Audience, JWKSURL: cfg.JWKSURL,
		TokenTypes: cfg.TokenTypes, AllowInsecureHTTP: cfg.AllowInsecureHTTP,
		ActorIDClaim: cfg.Claims.Actor, TenantClaim: cfg.Claims.Tenant, CompanyClaim: cfg.Claims.Company, ActorKindClaim: cfg.Claims.ActorKind,
		Logger: cfg.Logger})
	if err != nil {
		return nil, err
	}
	p.verifier = verifier
	c, err := p.ContextsWithOptions(PlatformConfig{DisableCRM: cfg.DisableCRM})
	if err != nil {
		return nil, err
	}
	tc := httpapi.Config{EVD: c.EVD, PTY: c.PTY, CAT: c.CAT, INQ: c.INQ, POL: c.POL, REF: c.REF, SUP: c.SUP, CST: c.CST, TRD: c.TRD, PUR: c.PUR, QLT: c.QLT, STK: c.STK, MFG: c.MFG, Verifier: oidc.HeaderVerifier{Tokens: verifier},
		Clock: bento.SystemClock{}, Logger: cfg.Logger, Ready: p.ready, Metrics: cfg.Metrics}
	if c.CRM != nil {
		// A nil *Module stored in the interface would still be non-nil and panic on the route.
		tc.CRM = c.CRM
	}
	tc.STL = c.STL
	tc.CNX = c.CNX
	tc.FUL = c.FUL
	tc.CLM = c.CLM
	tc.ICO = c.ICO
	tc.TSK = c.TSK
	tc.AI = c.AI
	if c.EXT != nil {
		tc.EXT = c.EXT
	}
	own, err := p.newDB()
	if err != nil {
		return nil, err
	}
	tc.Own, tc.Names = authorization.Own{DB: own}, authorization.Names{DB: own}
	platform, err := accounts.NewLedger(own, append(accounts.Rules(), messaging.ListRule())...)
	if err != nil {
		return nil, err
	}
	tc.Accounts, tc.DeadLetters = accounts.Directory{Ledger: platform}, messaging.Letters{Ledger: platform}
	if cfg.ReplaySinkURL != "" || cfg.ReplayDispatch {
		rc := ReplayConfig{SinkURL: cfg.ReplaySinkURL, PublishTimeout: cfg.ReplayPublishTimeout}
		if cfg.ReplayDispatch {
			if rc.Publisher, err = c.Dispatcher(); err != nil {
				return nil, err
			}
		}
		replayer, err := p.Replayer(rc)
		if err != nil {
			return nil, err
		}
		tc.Replayer = replayer
	}
	return httpapi.New(tc)
}

// VerifyIssuer loads the issuer's keys now, so a wrong issuer or JWKS URL fails at start-up.
func (p *Platform) VerifyIssuer(ctx context.Context) error {
	if p.verifier == nil {
		return errors.New("bootstrap: API not built")
	}
	return p.verifier.Refresh(ctx)
}

// AssignRoles gives an actor exactly roles (role templates or tenant roles, BC-D02) and derives its
// permissions; a forbidden combination is refused with authorization.ErrSeparationOfDuties. It is
// an operator's change like Provision; dataScope and team are set as Provision sets them.
func (p *Platform) AssignRoles(ctx context.Context, scope kernel.Scope, actor kernel.ActorRef, roles []string, dataScope authorization.DataScope, team string) (int64, error) {
	return p.inAuthority(ctx, scope, func(ctx context.Context, exec bentopg.Executor, g authorization.Grants, now time.Time) (int64, error) {
		if err := g.Provision(ctx, exec, scope); err != nil {
			return 0, err
		}
		epoch, err := g.AssignRoles(ctx, exec, scope, actor, roles, now)
		if err == nil && dataScope != "" {
			epoch, err = g.SetDataScope(ctx, exec, scope, actor.ID, dataScope, team, now)
		}
		return epoch, err
	})
}

// DefineRole defines a tenant role that merges role templates; a forbidden combination is refused.
func (p *Platform) DefineRole(ctx context.Context, scope kernel.Scope, code, name string, templates []string) (int64, error) {
	return p.inAuthority(ctx, scope, func(ctx context.Context, exec bentopg.Executor, g authorization.Grants, now time.Time) (int64, error) {
		if err := g.Provision(ctx, exec, scope); err != nil {
			return 0, err
		}
		return g.DefineRole(ctx, exec, scope, code, name, templates, now)
	})
}

func (p *Platform) inAuthority(ctx context.Context, scope kernel.Scope, fn func(context.Context, bentopg.Executor, authorization.Grants, time.Time) (int64, error)) (int64, error) {
	db, err := p.newDB()
	if err != nil {
		return 0, err
	}
	var epoch int64
	err = bento.ScopeTransactor{DB: db, Scope: scope}.WithinTransaction(ctx, func(ctx context.Context) error {
		exec, err := db.RequireExecutor(ctx)
		if err != nil {
			return err
		}
		epoch, err = fn(ctx, exec, authorization.Grants{}, bento.SystemClock{}.Now())
		return err
	})
	return epoch, err
}

// AssignRolesFor is AssignRoles from plain operator input, for cmd/brant-admin.
func (p *Platform) AssignRolesFor(ctx context.Context, tenant, company, actorID, kind string, roles []string, dataScope, team string) (int64, error) {
	scope, err := kernel.NewScope(tenant, company)
	if err != nil {
		return 0, err
	}
	actor, err := kernel.NewActorRef(kernel.ActorKind(kind), actorID)
	if err != nil {
		return 0, err
	}
	if dataScope != "" && !authorization.DataScope(dataScope).Valid() {
		return 0, fmt.Errorf("bootstrap: data scope %q is not own, team or company", dataScope)
	}
	return p.AssignRoles(ctx, scope, actor, roles, authorization.DataScope(dataScope), team)
}

// RevokeFor closes an actor's account in a company, for cmd/brant-admin: from its commit on every
// request of the actor there is refused, whatever its token says and however long that lives. The roles
// stay recorded; AssignRoles or Provision opens the account again.
func (p *Platform) RevokeFor(ctx context.Context, tenant, company, actorID string) (int64, error) {
	scope, err := kernel.NewScope(tenant, company)
	if err != nil {
		return 0, err
	}
	return p.inAuthority(ctx, scope, func(ctx context.Context, exec bentopg.Executor, g authorization.Grants, now time.Time) (int64, error) {
		return g.Revoke(ctx, exec, scope, actorID, now)
	})
}

// NameFor gives an actor's account in a company the name its colleagues know it by, or takes it away when
// name is empty, for cmd/brant-admin.
func (p *Platform) NameFor(ctx context.Context, tenant, company, actorID, name string) error {
	scope, err := kernel.NewScope(tenant, company)
	if err != nil {
		return err
	}
	_, err = p.inAuthority(ctx, scope, func(ctx context.Context, exec bentopg.Executor, g authorization.Grants, _ time.Time) (int64, error) {
		return 0, g.SetName(ctx, exec, scope, actorID, name)
	})
	return err
}

// DefineRoleFor is DefineRole from plain operator input, for cmd/brant-admin.
func (p *Platform) DefineRoleFor(ctx context.Context, tenant, company, code, name string, templates []string) (int64, error) {
	scope, err := kernel.NewScope(tenant, company)
	if err != nil {
		return 0, err
	}
	return p.DefineRole(ctx, scope, code, name, templates)
}
