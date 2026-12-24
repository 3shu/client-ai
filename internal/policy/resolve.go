package policy

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/3shu/client-ai/internal/core"
	"github.com/3shu/client-ai/internal/i18n"
	"github.com/3shu/client-ai/internal/security"
)

// Exception widens a corporate limit for one project until a date
// (docs/politicas.md, "Excepciones corporativas").
type Exception struct {
	Project    string
	Key        string // policy path, e.g. models.allowed
	Value      *yaml.Node
	Reason     string
	ApprovedBy string
	Expires    time.Time // last valid day, local time
	File       string
}

// expired reports whether the last valid day is over.
func (e Exception) expired(now time.Time) bool { return !now.Before(e.Expires.AddDate(0, 0, 1)) }

// Input is everything Resolve needs. It reads neither the disk nor the
// clock. The layers must have passed validation.
type Input struct {
	Root    string // ~/.client-ai, only to shorten paths in messages
	Project string
	Scope   string // personal or the organization id
	Now     time.Time

	Profile      *Values
	Organization *Values // nil for a personal project
	Repository   *Values
	Task         *Values // nil without task options
	Exceptions   []Exception
}

// Resolved is one key of the effective policy and how it was decided.
type Resolved struct {
	Key   Key
	Value any
	// Origins are the values Value comes from. For a preference there is
	// one: what was asked for, before adjusting it to the policy.
	Origins    []Value
	Discarded  []Value
	Limits     []Value // the policy that bounds a preference
	Adjustment string  // why a preference is not the one asked for
}

// Effective is the policy of one repository.
type Effective struct {
	Project string
	Scope   string
	Items   []Resolved // policy, preferences and conventions, each sorted by path
	Rules   []security.Rule
	Hash    string

	root string
}

// Get returns the key at "block.path".
func (e *Effective) Get(full string) (Resolved, bool) {
	for _, r := range e.Items {
		if r.Key.full() == full {
			return r, true
		}
	}
	return Resolved{}, false
}

func (k Key) full() string { return k.Block + "." + k.Path }

type resolver struct {
	in       Input
	defaults map[string]any
	diags    core.Diagnostics
	eff      *Effective
}

// Resolve combines the five layers. It returns nil when an error stops the
// session; the warnings are in the diagnostics in both cases.
func Resolve(in Input) (*Effective, core.Diagnostics) {
	r := &resolver{in: in, defaults: Defaults(),
		eff: &Effective{Project: in.Project, Scope: in.Scope, Rules: append([]security.Rule{}, security.FixedRules...), root: in.Root}}
	r.applyExceptions()
	keys := Schema()
	for _, k := range keys {
		if k.Block == BlockPolicy {
			r.policy(k)
		}
	}
	models, _ := r.eff.Get("policy.models.allowed")
	if len(models.Value.([]string)) == 0 {
		var lists []string
		for _, o := range models.Origins {
			lists = append(lists, fmt.Sprintf("%s (%s)", Show(o.Data), source(in.Root, o)))
		}
		r.add(core.CodeNoModelAllowed, core.SeverityError, models.Origins[len(models.Origins)-1],
			i18n.T("No model remains authorized: ", "Ningún modelo queda autorizado: ")+strings.Join(lists, i18n.T(" and ", " y "))+".",
			i18n.T("Leave at least one model in common in policy.models.allowed.", "Deja al menos un modelo en común en policy.models.allowed."))
		return nil, r.diags
	}
	for _, k := range keys {
		if k.Block == BlockPreferences {
			r.preference(k)
		}
	}
	r.conventions()
	r.eff.Hash = r.eff.hash()
	return r.eff, r.diags
}

func (r *resolver) add(code string, sev core.Severity, at Value, msg, hint string) {
	r.diags = append(r.diags, core.Diagnostic{Code: code, Severity: sev, File: at.File, Line: at.Line, Col: at.Col, Msg: msg, Hint: hint})
}

// applyExceptions replaces the organization's value with the exceptions in
// force for this project, on a copy of the layer.
func (r *resolver) applyExceptions() {
	if r.in.Organization == nil {
		return
	}
	org := NewValues(LayerOrganization)
	for k, v := range r.in.Organization.Items {
		org.Items[k] = v
	}
	for _, e := range r.in.Exceptions {
		k, ok := Lookup(BlockPolicy, e.Key)
		if e.Project != r.in.Project || !ok {
			continue
		}
		day := e.Expires.Format("2006-01-02")
		v := Value{Layer: LayerOrganization, Data: decode(k, e.Value), File: e.File, Line: e.Value.Line, Col: e.Value.Column,
			Note: i18n.T("exception until ", "excepción hasta el ") + day}
		if e.expired(r.in.Now) {
			r.add(core.CodeExceptionExpired, core.SeverityWarning, v,
				fmt.Sprintf(i18n.T("The exception to %s for %s expired on %s.", "La excepción de %s para %s venció el %s."), k.full(), e.Project, day),
				i18n.T("The general policy applies. Renew the exception or remove it.",
					"Rige la política general. Renueva la excepción o quítala."))
			continue
		}
		org.Items[k.full()] = v
	}
	r.in.Organization = org
}

func (r *resolver) product(k Key) Value {
	v := Value{Layer: LayerProduct, Data: r.defaults[k.full()]}
	if k.Fixed {
		v.Note = i18n.T("fixed rule", "regla fija")
	}
	return v
}

// policy merges one key. The layers go from organization to task, so that
// a layer is warned only when it asks for more than the previous ones left.
func (r *resolver) policy(k Key) {
	res := Resolved{Key: k}
	start := func(v Value) { res.Value, res.Origins = v.Data, []Value{v} }

	// The product value is a ceiling when the organization says nothing,
	// and always for a fixed key, so no layer can move it.
	if k.Fixed {
		start(r.product(k))
	} else if r.in.Organization != nil {
		if _, ok := r.in.Organization.Items[k.full()]; !ok {
			start(r.product(k))
		}
	}
	for _, l := range []*Values{r.in.Organization, r.in.Profile, r.in.Repository, r.in.Task} {
		if l == nil {
			continue
		}
		if l.Layer == LayerTask && res.Origins == nil {
			start(r.product(k)) // the task can never exceed it
		}
		v, ok := l.Items[k.full()]
		if !ok {
			continue
		}
		if k.OfProject && l.Layer == LayerProfile && r.in.Scope == core.PersonalScope && r.in.Organization == nil && r.in.Repository != nil {
			if _, own := r.in.Repository.Items[k.full()]; own {
				v.Note = i18n.T("the repository has its own", "el repositorio tiene el suyo")
				res.Discarded = append(res.Discarded, v)
				continue
			}
		}
		if res.Origins == nil {
			start(v)
			continue
		}
		out, excess := merge(k, res.Value, v.Data)
		if excess != nil {
			limit := res.Origins[len(res.Origins)-1].Layer.Name()
			r.add(core.CodeLimitDiscarded, core.SeverityWarning, v,
				fmt.Sprintf(i18n.T("%s: the %s layer asks for %s, which widens the limit.", "%s: la capa %s pide %s, que amplía el límite."), k.full(), l.Layer.Name(), Show(excess)),
				fmt.Sprintf(i18n.T("It is discarded; the limit is %s (%s layer).", "Se descarta; el límite es %s (capa %s)."), Show(res.Value), limit))
			d := v
			d.Data, d.Note = excess, i18n.T("widens the limit", "amplía el límite")
			res.Discarded = append(res.Discarded, d)
		}
		if reflect.DeepEqual(out, res.Value) {
			continue
		}
		list, isList := res.Value.([]string)
		if !isList || (k.Merge == MergeUnion && len(list) == 0) {
			res.Origins = nil // the new value replaces the old one
		}
		res.Value, res.Origins = out, append(res.Origins, v)
	}
	if res.Origins == nil {
		start(r.product(k))
	}
	r.eff.Items = append(r.eff.Items, res)
}

// preference takes the most specific layer that defines the key and
// adjusts it to the policy.
func (r *resolver) preference(k Key) {
	res := Resolved{Key: k}
	if k.Default == nil {
		r.unusedRole(k)
		return
	}
	for _, l := range []*Values{r.in.Task, r.in.Repository, r.in.Profile} {
		if l == nil {
			continue
		}
		v, ok := l.Items[k.full()]
		switch {
		case !ok:
		case res.Origins == nil:
			res.Origins = []Value{v}
		default:
			v.Note = i18n.T("lower precedence", "menor precedencia")
			res.Discarded = append(res.Discarded, v)
		}
	}
	if res.Origins == nil {
		res.Origins = []Value{r.product(k)}
	}
	asked := res.Origins[0]
	res.Value = asked.Data
	r.adjust(&res)
	if res.Adjustment != "" && asked.Layer != LayerProduct {
		r.add(core.CodePreferenceAdjusted, core.SeverityWarning, asked,
			fmt.Sprintf("%s: %s.", k.full(), res.Adjustment), i18n.T("Effective value: ", "Valor efectivo: ")+Show(res.Value)+".")
	}
	r.eff.Items = append(r.eff.Items, res)
}

// unusedRole warns about a role that no longer exists. It stays out of the
// effective policy.
func (r *resolver) unusedRole(k Key) {
	for _, l := range []*Values{r.in.Task, r.in.Repository, r.in.Profile} {
		if l == nil {
			continue
		}
		if v, ok := l.Items[k.full()]; ok {
			r.add(core.CodeRoleUnused, core.SeverityWarning, v, k.full()+i18n.T(" has no effect.", " no tiene efecto."), UnusedRoleHint())
		}
	}
}

// UnusedRoleHint explains the roles tester and documenter.
func UnusedRoleHint() string {
	return i18n.T("The implementer also writes the tests and the documentation; use models_by_role.implementer.",
		"El implementer escribe también las pruebas y la documentación; usa models_by_role.implementer.")
}

// adjust bounds a preference with the policy key that limits it. workflow
// passes as text until week 8 defines it.
func (r *resolver) adjust(res *Resolved) {
	limit := func(path string) any {
		p, _ := r.eff.Get(BlockPolicy + "." + path)
		res.Limits = p.Origins
		return p.Value
	}
	switch path := res.Key.Path; {
	case path == "model" || strings.HasPrefix(path, "models_by_role."):
		asked := res.Value.(string)
		if got := nearest(res.Key, asked, limit("models.allowed").([]string)); got != asked {
			res.Value = got
			res.Adjustment = asked + i18n.T(" is not authorized; the closest allowed one is used", " no está autorizado; se usa el permitido más cercano")
		}
	case path == "parallel_agents":
		if maximum := limit("limits.max_parallel_agents").(int); res.Value.(int) > maximum {
			res.Adjustment = fmt.Sprintf(i18n.T("%d exceeds the maximum number of agents; %d is used", "%d supera el máximo de agentes; se usa %d"), res.Value, maximum)
			res.Value = maximum
		}
	case path == "tools":
		servers := limit("mcp.allowed_servers").([]string)
		kept, removed := []string{}, []string{}
		for _, tool := range res.Value.([]string) {
			if toolAllowed(tool, servers) {
				kept = append(kept, tool)
			} else {
				removed = append(removed, tool)
			}
		}
		if len(removed) > 0 {
			res.Value = kept
			res.Adjustment = i18n.T(Show(removed)+" is removed; its MCP server is not allowed", "se quita "+Show(removed)+"; su servidor MCP no está permitido")
		}
	}
}

// nearest is the highest allowed model that does not exceed the one asked
// for or, failing that, the lowest one above. allowed is not empty and
// follows the schema order.
func nearest(k Key, asked string, allowed []string) string {
	best := allowed[0]
	for _, m := range allowed {
		if rank(k, m) <= rank(k, asked) {
			best = m
		}
	}
	return best
}

// toolAllowed accepts every tool that does not belong to an MCP server
// outside the list. Being a preference, it grants no permission.
func toolAllowed(tool string, servers []string) bool {
	tool = strings.TrimSpace(tool)
	if !strings.HasPrefix(tool, "mcp__") {
		return true
	}
	for _, s := range servers {
		if tool == "mcp__"+s || strings.HasPrefix(tool, "mcp__"+s+"__") {
			return true
		}
	}
	return false
}

// conventions resolves each identifier: repository, organization and then
// profile, unless the organization locked it.
func (r *resolver) conventions() {
	found := map[string][]Value{}
	for _, l := range []*Values{r.in.Repository, r.in.Organization, r.in.Profile} {
		if l == nil {
			continue
		}
		for full, v := range l.Items {
			if id, ok := strings.CutPrefix(full, BlockConventions+"."); ok {
				if v.Locked {
					v.Note = i18n.T("locked", "bloqueada")
					found[id] = append([]Value{v}, found[id]...)
				} else {
					found[id] = append(found[id], v)
				}
			}
		}
	}
	ids := make([]string, 0, len(found))
	for id := range found {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		winner := found[id][0]
		res := Resolved{Key: Key{Block: BlockConventions, Path: id, Kind: KindText}, Value: winner.Data, Origins: []Value{winner}}
		for _, v := range found[id][1:] {
			v.Note = i18n.T("lower precedence", "menor precedencia")
			if winner.Locked {
				v.Note = i18n.T("the organization locks it", "la organización la bloquea")
				r.add(core.CodeConventionDiscarded, core.SeverityWarning, v,
					fmt.Sprintf(i18n.T("%s: the rule of the %s layer is discarded because the organization locks it.",
						"%s: se descarta la regla de la capa %s porque la organización la bloquea."), res.Key.full(), v.Layer.Name()),
					i18n.T("The one of the organization applies: ", "Rige la de la organización: ")+winner.Data.(string))
			}
			res.Discarded = append(res.Discarded, v)
		}
		r.eff.Items = append(r.eff.Items, res)
	}
}

// hash identifies the policy itself: project, scope, values and
// conventions, without paths or origins. Lists are sets, so their order
// does not count; encoding/json sorts the keys.
func (e *Effective) hash() string {
	values := map[string]any{}
	for _, r := range e.Items {
		v := r.Value
		if list, ok := v.([]string); ok {
			sorted := append([]string{}, list...)
			sort.Strings(sorted)
			v = sorted
		}
		values[r.Key.full()] = v
	}
	data, err := json.Marshal(map[string]any{"project": e.Project, "scope": e.Scope, "values": values})
	if err != nil {
		panic(err) // only strings, integers, booleans and lists of strings
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
