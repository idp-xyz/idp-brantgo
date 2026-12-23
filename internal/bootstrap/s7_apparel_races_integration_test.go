//go:build integration

package bootstrap_test

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	inqapi "go.idp.xyz/idp-brant/internal/contexts/inq/api"
	qltapi "go.idp.xyz/idp-brant/internal/contexts/qlt/api"
	"go.idp.xyz/idp-brant/internal/foundation/database/pgtest"
	"go.idp.xyz/idp-brant/internal/foundation/plugin"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// NB-13: two races of the apparel plugin on PostgreSQL 16, each in both orders of commit. A command
// that must commit second is held after all its writes and before its commit, by a transaction that
// holds its idempotency key (keyBlocker), so the order is the test's and not the scheduler's; the
// last part of each test runs both sides without a hold and requires the rule of any order.

// pluginRace is a company whose administrator changes the plugin's activation and opens documents.
type pluginRace struct {
	*world
	d     *downstream
	admin context.Context
}

func newPluginRace(t *testing.T) *pluginRace {
	w := newWorld(t)
	return &pluginRace{world: w, d: newDownstream(w), admin: w.actor("admin.ext", extPerms()...)}
}

func (r *pluginRace) enable() {
	r.t.Helper()
	_, err := r.c.EXT.Enable(r.admin, plugin.EnablePlugin{IdempotencyKey: r.key(), PluginID: plugin.ApparelPluginID})
	r.must(err)
}

func (r *pluginRace) drain(key string) error {
	_, err := r.c.EXT.EnterReadOnly(r.admin, plugin.EnterReadOnlyPlugin{IdempotencyKey: key, PluginID: plugin.ApparelPluginID})
	return err
}

func (r *pluginRace) disable(key string) error {
	_, err := r.c.EXT.Disable(r.admin, plugin.DisablePlugin{IdempotencyKey: key, PluginID: plugin.ApparelPluginID})
	return err
}

// open saves a new apparel inquiry: a command that opens a document of the plugin's profile.
func (r *pluginRace) open(id, key string) error {
	_, err := r.save(r.admin, inqapi.SaveRfq{IdempotencyKey: key, RfqID: id, DocumentProfile: "apparel",
		Lines: []inqapi.RfqLine{{LineID: "L1", RequestedItem: "待核实成衣"}}})
	return err
}

// is requires the activation's status and whether inquiry id exists.
func (r *pluginRace) is(status, id string, exists bool) {
	r.t.Helper()
	if got := pluginStatus(r.t, r.world, r.admin, plugin.ApparelPluginID); got != status {
		r.t.Fatalf("the plugin is %s, want %s", got, status)
	}
	if n := r.count("company.A", "brant_inq.customer_rfq WHERE rfq_id = '"+id+"'"); (n == 1) != exists {
		r.t.Fatalf("%d inquiries %s, want one: %v", n, id, exists)
	}
}

// close cancels inquiry id and disables the draining plugin, which has nothing open then.
func (r *pluginRace) close(id string) {
	r.t.Helper()
	_, err := r.c.INQ.CancelRfq(r.admin, inqapi.CancelRfq{IdempotencyKey: r.key(), RfqID: id, ExpectedVersion: 1, Reason: "客户取消"})
	r.must(err)
	r.must(r.disable(r.key()))
}

func (r *pluginRace) changed(err error) {
	r.t.Helper()
	if code(err) != kernel.CodeVersionConflict || path(err) != "/args/plugin_id" ||
		reasonOf(err) != "The plugin's activation changed while the command was prepared; send plugin.disable again" {
		r.t.Fatalf("plugin.disable prepared for another activation: %v (%s)", err, reasonOf(err))
	}
}

// The command that opens a document holds the activation FOR SHARE from PluginGuard v1 to its
// commit, and both lifecycle commands lock it FOR UPDATE. So a document that commits first is one
// plugin.disable finds open; when a lifecycle command commits first, the guard that waited reads
// what it wrote and the document is refused. plugin.disable decides only for the activation it read
// the open work of (TSK-INV-005): one it read before the plugin drained, or before the plugin was
// disabled, enabled and drained again, is sent again.
func TestDisablingThePluginRacesACommandThatOpensADocument(t *testing.T) {
	t.Run("the document commits first", func(t *testing.T) {
		r := newPluginRace(t)
		r.enable()
		key := r.key()
		blocker, release := r.d.keyBlocker(t, "brant_inq", inqapi.CommandSaveRfq, key)
		opened, drained, disabled := make(chan error, 1), make(chan timed, 1), make(chan timed, 1)
		go func() { opened <- r.open("rfq.1", key) }()
		await(t, "the inquiry is written and its command waits to commit", func() bool { return r.d.blocks(blocker) }, opened)
		opener := blockedBy(t, blocker)[0]
		drainKey, disableKey := r.key(), r.key()
		go func() { err := r.drain(drainKey); drained <- timed{time.Now(), err} }()
		await(t, "plugin.enter_readonly waits for the inquiry", func() bool { return len(blockedBy(t, opener)) == 1 }, drained)
		drainer := blockedBy(t, opener)[0]
		// plugin.disable reads the activation while it is still active, so it reads no open work, and waits.
		go func() { err := r.disable(disableKey); disabled <- timed{time.Now(), err} }()
		await(t, "plugin.disable waits behind it", func() bool { return len(blockedBy(t, drainer)) == 1 }, disabled)
		released := time.Now()
		release()
		r.must(<-opened)
		if v := <-drained; v.err != nil || !v.at.After(released) {
			t.Fatalf("plugin.enter_readonly %v, after the inquiry: %v", v.err, v.at.After(released))
		}
		v := <-disabled
		r.changed(v.err)
		r.is(plugin.StatusDraining, "rfq.1", true)
		// Sent again it finds the inquiry, and disables once the inquiry is closed.
		if err := r.disable(r.key()); code(err) != plugin.CodePluginInUse {
			t.Fatalf("plugin.disable with an open inquiry: %v", err)
		}
		r.close("rfq.1")
		r.is(plugin.StatusDisabled, "rfq.1", true)
	})

	for _, c := range []struct {
		name, command, after string
		drains               bool // the plugin drains before the race
		run                  func(r *pluginRace, key string) error
	}{
		{"plugin.enter_readonly commits first", plugin.CommandEnterReadOnly, plugin.StatusDraining, false, (*pluginRace).drain},
		{"plugin.disable commits first", plugin.CommandDisable, plugin.StatusDisabled, true, (*pluginRace).disable},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newPluginRace(t)
			r.enable()
			if c.drains {
				r.must(r.drain(r.key()))
			}
			key, openKey := r.key(), r.key()
			blocker, release := r.d.keyBlocker(t, "brant_ext", c.command, key)
			ran, opened := make(chan error, 1), make(chan timed, 1)
			go func() { ran <- c.run(r, key) }()
			await(t, c.command+" wrote the activation and waits to commit", func() bool { return r.d.blocks(blocker) }, ran)
			holder := blockedBy(t, blocker)[0]
			go func() { err := r.open("rfq.2", openKey); opened <- timed{time.Now(), err} }()
			await(t, "the opening command waits at its guard", func() bool { return len(blockedBy(t, holder)) == 1 }, opened)
			released := time.Now()
			release()
			r.must(<-ran)
			v := <-opened
			if code(v.err) != plugin.CodePluginNotEnabled || path(v.err) != "/args/document_profile" || !v.at.After(released) {
				t.Fatalf("the inquiry after %s: %v at %s, after it: %v", c.command, v.err, path(v.err), v.at.After(released))
			}
			r.is(c.after, "rfq.2", false)
		})
	}

	// plugin.disable reads that nothing is open; before it locks the activation the plugin is disabled
	// by another administrator, enabled again, an inquiry is opened, and the plugin drains again. The
	// activation is draining as it was, and is not the one the read was made for.
	t.Run("the activation goes round while plugin.disable reads", func(t *testing.T) {
		r := newPluginRace(t)
		r.enable()
		r.must(r.drain(r.key()))
		db, err := bentopg.NewDB(pgtest.AppPool(t))
		r.must(err)
		var once sync.Once
		slow, err := plugin.New(db, r.c.EXT.Registry, plugin.InFlightFunc(func(ctx context.Context, profile plugin.DocumentProfile) (bool, error) {
			open, err := r.c.EXT.InFlight.InFlight(ctx, profile)
			once.Do(func() {
				r.must(r.disable(r.key()))
				r.enable()
				r.must(r.open("rfq.3", r.key()))
				r.must(r.drain(r.key()))
			})
			return open, err
		}))
		r.must(err)
		_, err = slow.Disable(r.admin, plugin.DisablePlugin{IdempotencyKey: r.key(), PluginID: plugin.ApparelPluginID})
		r.changed(err)
		r.is(plugin.StatusDraining, "rfq.3", true)
		if err = r.disable(r.key()); code(err) != plugin.CodePluginInUse {
			t.Fatalf("plugin.disable with an open inquiry: %v", err)
		}
	})

	// Without a hold: whichever comes first, the plugin is never disabled over an open inquiry.
	t.Run("at once", func(t *testing.T) {
		r := newPluginRace(t)
		for round := range 8 {
			r.enable()
			id := "rfq.round." + string(rune('a'+round))
			openKey, drainKey, keys := r.key(), r.key(), []string{r.key(), r.key(), r.key()}
			var opened, disabled error
			var wg sync.WaitGroup
			start := make(chan struct{})
			wg.Go(func() { <-start; opened = r.open(id, openKey) })
			wg.Go(func() {
				<-start
				if disabled = r.drain(drainKey); disabled != nil {
					return
				}
				for _, key := range keys {
					if disabled = r.disable(key); code(disabled) != kernel.CodeVersionConflict {
						return
					}
				}
			})
			close(start)
			wg.Wait()
			switch {
			case opened == nil && code(disabled) == plugin.CodePluginInUse:
				r.is(plugin.StatusDraining, id, true)
				r.close(id)
			case code(opened) == plugin.CodePluginNotEnabled && disabled == nil:
				r.is(plugin.StatusDisabled, id, false)
			default:
				t.Fatalf("round %d: the inquiry %v, plugin.disable %v", round, opened, disabled)
			}
		}
	})
}

// sibling is one size of colour RED of an order, delivered on a commitment line of its own.
type sibling struct {
	inspection string
	record     qltapi.RecordInspection
	grant      qltapi.GrantRelease
}

// siblings are RED M with dye lot LOT-M and RED L with dye lot LOT-L of order "order."+n, 120 pieces
// each, not inspected yet. The style asks for the same dye lot of one colour (same_lot_per_color).
func (a *apparelQlt) siblings(n string) (m, l *sibling) {
	one := func(size, sku string) *sibling {
		line := apparelLine("commitment."+n+"."+size, "120", sku)
		line.OrderID = "order." + n
		a.subjects.put(line)
		s := &sibling{inspection: "insp." + n + "." + size}
		s.record = a.inspection(s.inspection, line.Ref, "120", "120", checks(washed("LOT-"+size)))
		s.grant = a.grantCmd("rel."+n+"."+size, line.Ref, "120")
		return s
	}
	return one("M", "sku.1"), one("L", "sku.2")
}

func (a *apparelQlt) recordOf(s *sibling) error {
	_, err := a.q.RecordInspection(a.qc, s.record)
	return err
}

func (a *apparelQlt) grantOf(s *sibling) error {
	_, err := a.q.GrantRelease(a.qc, s.grant)
	return err
}

// mixed requires err to be the refusal of a release of s for the colour's two dye lots.
func (a *apparelQlt) mixed(what string, err error, s *sibling) {
	a.t.Helper()
	if code(err) != qltapi.CodeQualityReleaseExceedsConforming || path(err) != "/inspections/"+s.inspection+"/apparel_checks" ||
		!strings.Contains(reasonOf(err), "comes from the dye lots LOT-L, LOT-M") {
		a.t.Fatalf("%s: %v at %s (%s)", what, err, path(err), reasonOf(err))
	}
}

// QLT-INV-003, same_lot_per_color: an inspection locks its own subject, so two inspections of
// sibling sizes commit without waiting for each other. A release reads the committed inspections of
// the colour on every subject, after its own is committed: the size whose inspection commits second
// sees both, whatever the order, and of two dye lots no concession covers at most one is released.
func TestSiblingSizesInspectedAtOnceWithDifferentDyeLots(t *testing.T) {
	a := newApparelQlt(t)
	d := newDownstream(a.world)
	releases := func(n string) int {
		return a.count("company.A", "brant_qlt.quality_release WHERE order_id = 'order."+n+"'")
	}

	for _, c := range []struct {
		name string
		n    string
		of   func(m, l *sibling) (first, second *sibling)
	}{
		{"M commits first", "m", func(m, l *sibling) (*sibling, *sibling) { return m, l }},
		{"L commits first", "l", func(m, l *sibling) (*sibling, *sibling) { return l, m }},
	} {
		// The second inspection is written and not committed while the first one commits and is released
		// on: the release sees one dye lot. The second one's release sees both.
		t.Run(c.name, func(t *testing.T) {
			first, second := c.of(a.siblings(c.n))
			blocker, release := d.keyBlocker(t, "brant_qlt", qltapi.CommandRecordInspection, second.record.IdempotencyKey)
			recorded := make(chan error, 1)
			go func() { recorded <- a.recordOf(second) }()
			await(t, "the second inspection is written and waits to commit", func() bool { return d.blocks(blocker) }, recorded)
			a.must(a.recordOf(first))
			a.must(a.grantOf(first))
			release()
			a.must(<-recorded)
			a.mixed("the size inspected second", a.grantOf(second), second)
			if n := releases(c.n); n != 1 {
				t.Fatalf("%d releases", n)
			}
		})
		// Both inspections commit before either release: neither size is released.
		t.Run(c.name+", both before a release", func(t *testing.T) {
			first, second := c.of(a.siblings(c.n + ".both"))
			blocker, release := d.keyBlocker(t, "brant_qlt", qltapi.CommandRecordInspection, second.record.IdempotencyKey)
			recorded := make(chan error, 1)
			go func() { recorded <- a.recordOf(second) }()
			await(t, "the second inspection is written and waits to commit", func() bool { return d.blocks(blocker) }, recorded)
			a.must(a.recordOf(first))
			release()
			a.must(<-recorded)
			a.mixed("the size inspected first", a.grantOf(first), first)
			a.mixed("the size inspected second", a.grantOf(second), second)
			if n := releases(c.n + ".both"); n != 0 {
				t.Fatalf("%d releases", n)
			}
		})
		// The first release is written and not committed: the other size is judged on the inspection
		// behind it, which is committed.
		t.Run(c.name+", its release in flight", func(t *testing.T) {
			first, second := c.of(a.siblings(c.n + ".held"))
			a.must(a.recordOf(first))
			blocker, release := d.keyBlocker(t, "brant_qlt", qltapi.CommandGrantRelease, first.grant.IdempotencyKey)
			granted := make(chan error, 1)
			go func() { granted <- a.grantOf(first) }()
			await(t, "the release is written and waits to commit", func() bool { return d.blocks(blocker) }, granted)
			a.must(a.recordOf(second))
			a.mixed("the other size", a.grantOf(second), second)
			release()
			a.must(<-granted)
			if n := releases(c.n + ".held"); n != 1 {
				t.Fatalf("%d releases", n)
			}
		})
	}

	// Without a hold: each size is inspected and released at once.
	t.Run("at once", func(t *testing.T) {
		for round := range 8 {
			n := "round." + string(rune('a'+round))
			m, l := a.siblings(n)
			both := []*sibling{m, l}
			errs := make([]error, 2)
			var wg sync.WaitGroup
			start := make(chan struct{})
			for i, s := range both {
				wg.Go(func() {
					<-start
					if errs[i] = a.recordOf(s); errs[i] == nil {
						errs[i] = a.grantOf(s)
					}
				})
			}
			close(start)
			wg.Wait()
			refused := 0
			for i, err := range errs {
				if err != nil {
					a.mixed("a size inspected at once with its sibling", err, both[i])
					refused++
				}
			}
			if refused == 0 || releases(n) != 2-refused {
				t.Fatalf("round %d: %v, %d releases", round, errs, releases(n))
			}
		}
	})
}
