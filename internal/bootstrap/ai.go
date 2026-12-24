package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"time"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/ai"
	"go.idp.xyz/idp-brant/internal/ai/adapters/model"
	"go.idp.xyz/idp-brant/internal/ai/adapters/model/openaicompat"
	"go.idp.xyz/idp-brant/internal/ai/capability"
	"go.idp.xyz/idp-brant/internal/ai/execution"
	"go.idp.xyz/idp-brant/internal/ai/executionevidence"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/foundation/plugin"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// q01Targets are the Q01 capabilities over the contexts' commands and reads (S4 G1).
func q01Targets(c *Contexts) capability.Q01Targets {
	return capability.Q01Targets{EVD: c.EVD, Extracts: c.EVD, INQ: c.INQ, CST: c.CST, CSTScenarios: c.CST, TRD: c.TRD,
		TRDAcceptance: c.TRD, TRDOrders: c.TRD, INQReads: c.INQ, CSTReads: c.CST, CSTLists: c.CST, POLLists: c.POL, POLRefs: c.POL,
		CATReads: c.CAT, PTYReads: c.PTY, PTYProfiles: c.PTY, TRDReads: c.TRD, TRDPrices: c.TRD, EVDReads: c.EVD, EVDExtracts: c.EVD,
		TRDOrderChecks: c.TRD}
}

// newAI assembles the AI layer (internal/ai; ADR-BR-003: not a bounded context) on db, a
// transaction owner of its own: the Q01 capabilities over the contexts' api (decision D-7), and the
// execution entry of task-bound steps over TSK and the request identities of the contexts a task
// step writes (S4 unit C2; decision D-2).
func newAI(db *bentopg.DB, c *Contexts) (*ai.Layer, error) {
	reg, err := capability.Q01Registry(q01Targets(c))
	if err != nil {
		return nil, err
	}
	opts := []ai.Option{ai.WithTasks(c.TSK, execution.Requests{EVD: c.EVD, INQ: c.INQ, SUP: c.SUP, CST: c.CST, TRD: c.TRD}),
		ai.WithSources(c.EVD)}
	if c.INQ != nil {
		// The runner reads a task's target RFQ as the agent to compare its document profile with the
		// task's bundle (review of S7-04, point 1).
		opts = append(opts, ai.WithInquiries(c.INQ))
	}
	// The apparel task profile (WBS S7-04), when the apparel plugin of this process registers one:
	// its own capability registry beside the Q01 one, and the reads its context is built from, each
	// made as the task's agent.
	if industry, ok := c.Plugins.IndustryFor(plugin.ProfileApparel); ok {
		apparel, err := capability.Apparel(q01Targets(c), industry)
		if err != nil {
			return nil, err
		}
		opts = append(opts, ai.WithIndustry(ai.IndustryProfile{Registration: industry, Registry: apparel.Registry, Unbound: apparel.Unbound,
			Reads: execution.IndustryReads{Rfqs: c.INQ, Skus: c.CAT, Styles: c.CAT, Snapshots: c.CST, Estimates: c.CST, BOMs: c.CST,
				Samples: c.CAT, Quotes: c.TRD, Configs: c.POL}}))
	}
	return ai.New(db, reg, opts...)
}

// AgentConfig configures the agent runner of brant-worker -agent.
type AgentConfig struct {
	// Scopes and Agents: the runner acts as each AI actor of Agents in each scope, on the tasks the
	// actor holds delegations for.
	Scopes []kernel.Scope
	Agents []string
	// Model is the model port: the scripted model by default, the OpenAI-compatible adapter for
	// live runs on the owner's machine (decision E-4); Profile describes it.
	Model   model.Port
	Profile executionevidence.ModelProfile
	// Accepts lists the SHA-256s of earlier ExecutionBundles the runner still runs (baseline 17.3).
	Accepts  []string
	MaxSteps int
	Logger   *slog.Logger
	// TraceDir, when set, is where the runner writes its local diagnostic trace of every turn: the
	// facts, the model's replies and the tool results in clear (execution.TraceDir; S4 G2). Off by
	// default; for synthetic trials on a developer's machine, never under CI and never evidence.
	// TraceSecrets are values the trace must never hold, such as the model service's key: a record
	// that would hold one is written with it replaced.
	TraceDir     string
	TraceSecrets []string
	// ModelTimeout is the timeout of one call of Model (ModelConfig.Timeout; the adapter's default
	// when zero). The runner states with every model call it reserves until when it may still
	// settle it, so that a call reserved and never settled — its worker was killed — is told from
	// one still in flight (execution.Runner.ModelTimeout).
	ModelTimeout time.Duration
}

// Agent assembles the agent runner over c: the Q01 bundle with cfg's model profile and the default
// budget of decision E-4, the runner reading a task's EVD source as its agent.
func (c *Contexts) Agent(cfg AgentConfig) (*execution.Runner, error) {
	if c.AI == nil {
		return nil, errors.New("bootstrap: the AI layer is not wired")
	}
	var trace *execution.TraceDir
	if cfg.TraceDir != "" {
		var err error
		if trace, err = execution.NewTraceDir(cfg.TraceDir, cfg.TraceSecrets...); err != nil {
			return nil, err
		}
	}
	if cfg.Logger != nil {
		// An action a plugin declares and the platform offers no agent is said once, at start, so that
		// "declared" is never mistaken for "available".
		for _, p := range c.AI.Industry {
			if len(p.Unbound) > 0 {
				cfg.Logger.Warn("industry actions declared by the plugin and not offered to agents", "plugin", p.Registration.Manifest.ID,
					"actions", strings.Join(p.Unbound, ","))
			}
		}
	}
	timeout := cfg.ModelTimeout
	if timeout <= 0 {
		timeout = openaicompat.DefaultTimeout
	}
	return c.AI.Runner(ai.RunnerConfig{Scopes: cfg.Scopes, Agents: cfg.Agents, Model: cfg.Model, Profile: cfg.Profile,
		Budget: execution.Q01DefaultBudget(), Accepts: cfg.Accepts, Sources: c.EVD, MaxSteps: cfg.MaxSteps, Logger: cfg.Logger, Trace: trace,
		ModelTimeout: timeout})
}

// Agent wires every context and returns the agent runner over them. Call it at most once per
// process, instead of Contexts.
func (p *Platform) Agent(cfg AgentConfig) (*execution.Runner, error) {
	c, err := p.Contexts()
	if err != nil {
		return nil, err
	}
	return c.Agent(cfg)
}

// ProvisionAgentRunner gives the agent runner's system actor (execution.RunnerActor,
// system:ai.runner) exactly execution.RunnerPermissions with data scope company in scope, creating
// the scope's authority row when it is missing (brant-admin agent). It is an operator's change like
// ProvisionInbox; the AI agents themselves get their role template (ai_q01_agent) with brant-admin
// assign. It returns the scope's authority epoch after the change.
func (p *Platform) ProvisionAgentRunner(ctx context.Context, scope kernel.Scope) (int64, error) {
	actor, err := kernel.NewActorRef(kernel.ActorSystem, execution.RunnerActor)
	if err != nil {
		return 0, err
	}
	return p.inAuthority(ctx, scope, func(ctx context.Context, exec bentopg.Executor, g authorization.Grants, now time.Time) (int64, error) {
		if err := g.Provision(ctx, exec, scope); err != nil {
			return 0, err
		}
		if _, err := g.Put(ctx, exec, scope, actor, execution.RunnerPermissions, now); err != nil {
			return 0, err
		}
		return g.SetDataScope(ctx, exec, scope, actor.ID, authorization.DataScopeCompany, "", now)
	})
}

// ProvisionAgentRunnerFor is ProvisionAgentRunner from plain operator input, for cmd/brant-admin.
func (p *Platform) ProvisionAgentRunnerFor(ctx context.Context, tenant, company string) (int64, error) {
	scope, err := kernel.NewScope(tenant, company)
	if err != nil {
		return 0, err
	}
	return p.ProvisionAgentRunner(ctx, scope)
}

// ModelConfig chooses the agent runner's model (brant-worker -model): "scripted" (the default and
// the only one in CI) answers the steps of Script, a script file's JSON (model.ParseScript);
// "openaicompat" calls an OpenAI-compatible service at BaseURL (decision E-4: the local service at
// http://127.0.0.1:8080) with the optional bearer APIKey, which the caller reads from the
// environment and which is never logged.
//
// Profile chooses what a call costs and which dialect the service speaks: "" (or "strata.local.v1") is a
// service that costs nothing; "openai.gpt-5.5.v1" is gpt-5.5 on OpenAI's own service at its list price
// (execution.GPT55Profile). A service that charges is never named by the free profile: its calls would be
// recorded at cost 0 and no budget would hold them.
type ModelConfig struct {
	Kind    string
	Name    string
	Profile string
	Script  []byte
	BaseURL string
	APIKey  string
	Timeout time.Duration
}

// Model kinds of ModelConfig.
const (
	ModelScripted     = "scripted"
	ModelOpenAICompat = "openaicompat"
)

// NewModel returns the model port of cfg and its profile (cost 0 unless cfg.Profile names a price list).
func NewModel(cfg ModelConfig) (model.Port, executionevidence.ModelProfile, error) {
	switch cfg.Kind {
	case ModelScripted, "":
		if cfg.Profile != "" {
			return nil, executionevidence.ModelProfile{}, errors.New("bootstrap: the scripted model has no other profile than its own")
		}
		if cfg.Name == "" {
			cfg.Name = "scripted-q01-v1"
		}
		steps, err := model.ParseScript(cfg.Script)
		if err != nil {
			return nil, executionevidence.ModelProfile{}, err
		}
		return model.NewScripted(cfg.Name, steps...), execution.ScriptedProfile(cfg.Name), nil
	case ModelOpenAICompat:
		if cfg.Name == "" {
			cfg.Name = "qwen3.8-flash-next-iq3_xxs"
		}
		profile := execution.StrataProfile(cfg.Name)
		switch cfg.Profile {
		case "", profile.ProfileID:
			if host := hostOf(cfg.BaseURL); host == "openai.com" || strings.HasSuffix(host, ".openai.com") {
				return nil, executionevidence.ModelProfile{}, fmt.Errorf("bootstrap: %s charges for its calls: name the price list, such as %s", host, execution.ProfileOpenAIGPT55)
			}
		case execution.ProfileOpenAIGPT55:
			var err error
			if profile, err = execution.GPT55Profile(cfg.Name); err != nil {
				return nil, executionevidence.ModelProfile{}, err
			}
		default:
			return nil, executionevidence.ModelProfile{}, fmt.Errorf("bootstrap: model profile %q is not strata.local.v1 or %s", cfg.Profile, execution.ProfileOpenAIGPT55)
		}
		c, err := openaicompat.New(openaicompat.Config{BaseURL: cfg.BaseURL, Model: cfg.Name, APIKey: cfg.APIKey, Timeout: cfg.Timeout,
			OpenAI: cfg.Profile == execution.ProfileOpenAIGPT55})
		if err != nil {
			return nil, executionevidence.ModelProfile{}, err
		}
		return c, profile, nil
	}
	return nil, executionevidence.ModelProfile{}, fmt.Errorf("bootstrap: model kind %q is not scripted or openaicompat", cfg.Kind)
}

// hostOf returns the host of a base URL in lower case, empty for one that is no URL.
func hostOf(base string) string {
	u, err := url.Parse(base)
	if err != nil {
		return ""
	}
	return strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
}

// ParseScopes reads "tenant/company" pairs separated by commas.
func ParseScopes(list string) ([]kernel.Scope, error) {
	var out []kernel.Scope
	for _, item := range strings.Split(list, ",") {
		tenant, company, ok := strings.Cut(strings.TrimSpace(item), "/")
		if !ok {
			return nil, fmt.Errorf("bootstrap: scope %q is not tenant/company", item)
		}
		s, err := kernel.NewScope(tenant, company)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, nil
}
