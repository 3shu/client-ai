// Package policy holds the reference schema of the policy and preferences
// blocks (docs/politicas.md, "Reglas de fusión por clave") and validates
// them. Resolve merges the five layers into the effective policy.
package policy

import (
	"sort"
	"strings"

	"github.com/3shu/client-ai/internal/i18n"
)

// Layer is one of the five configuration layers.
type Layer int

const (
	LayerProduct      Layer = 1 // built into the binary
	LayerProfile      Layer = 2 // profiles/<profile>.yaml
	LayerOrganization Layer = 3 // organizations/<id>/*.yaml
	LayerProject      Layer = 4 // projects/<id>.yaml
	LayerTask         Layer = 5 // client-ai start options or task file
)

// Name is the layer name shown to the user.
func (l Layer) Name() string {
	switch l {
	case LayerProduct:
		return i18n.T("product", "producto")
	case LayerProfile:
		return i18n.T("profile", "perfil")
	case LayerOrganization:
		return i18n.T("organization", "organización")
	case LayerProject:
		return i18n.T("repository", "repositorio")
	case LayerTask:
		return i18n.T("task", "tarea")
	}
	return i18n.T("unknown", "desconocida")
}

// Block names in a layer file.
const (
	BlockPolicy      = "policy"
	BlockPreferences = "preferences"
	BlockConventions = "conventions"
)

// Kind is the type of a key's value.
type Kind int

const (
	KindEnum     Kind = iota // one of Values
	KindInt                  // integer >= Min
	KindBool                 // true or false
	KindText                 // non-empty string
	KindEnumList             // list of Values
	KindTextList             // list of non-empty strings
	KindHostList             // list of hosts: exact names or *.domain
	KindDirList              // list of folders: absolute or under ~/
)

// Merge is how a key is combined across layers.
type Merge int

const (
	MergeIntersection Merge = iota // lists: only what every layer allows
	MergeUnion                     // lists: everything any layer adds
	MergeMin                       // integers: the smallest
	MergeMax                       // ordered values: the highest in Values
	MergeStrictest                 // permissions: deny > ask > allow
	MergeTrueWins                  // booleans: true if any layer says true
	MergeFalseWins                 // booleans: false if any layer says false
	MergeMostSpecific              // preferences: the most specific layer
)

// Key describes one leaf of the policy or preferences block.
type Key struct {
	Block   string   // BlockPolicy or BlockPreferences
	Path    string   // dotted path inside the block, e.g. limits.max_parallel_agents
	Kind    Kind     //
	Values  []string // allowed values for enums, in order where it matters
	Min     int      // minimum for KindInt
	Layers  []Layer  // layers that may define it
	Merge   Merge    //
	Default any      // product value: []string, int, bool, string; nil if none
	Fixed   bool     // the product value cannot be changed by any layer
	// OfProject: in the personal scope, the value of the repository replaces the
	// one of the profile, wider or not. Repositories do not share these.
	OfProject bool
}

var (
	models      = []string{"haiku", "sonnet", "opus"}
	permission  = []string{"allow", "ask", "deny"}
	reviewLevel = []string{"low", "medium", "high"}
	steps       = []string{"explore", "diagnose", "proposal", "specification", "design", "tasks", "plan", "implement", "apply", "verify"}
	// roleModels is the initial model of each orchestrator role. The ones
	// without a model are valid keys with no effect: the implementer also
	// writes tests and documentation.
	roleModels = map[string]any{"explorer": "haiku", "implementer": "sonnet", "reviewer": "sonnet",
		"architect": "opus", "security_reviewer": "opus", "tester": nil, "documenter": nil}

	policyLayers = []Layer{LayerProfile, LayerOrganization, LayerProject, LayerTask}
	prefLayers   = []Layer{LayerProfile, LayerProject, LayerTask}
	profileTask  = []Layer{LayerProfile, LayerTask}
)

func policyKey(path string, kind Kind, values []string, merge Merge, def any) Key {
	return Key{Block: BlockPolicy, Path: path, Kind: kind, Values: values, Layers: policyLayers, Merge: merge, Default: def}
}

func prefKey(path string, kind Kind, values []string, layers []Layer, def any) Key {
	return Key{Block: BlockPreferences, Path: path, Kind: kind, Values: values, Layers: layers, Merge: MergeMostSpecific, Default: def}
}

// schema is the reference table. A key that is not here is an error.
var schema = func() []Key {
	keys := []Key{
		policyKey("models.allowed", KindEnumList, models, MergeIntersection, []string{"haiku", "sonnet", "opus"}),
		policyKey("limits.max_parallel_agents", KindInt, nil, MergeMin, 3),
		policyKey("limits.max_delegation_depth", KindInt, nil, MergeMin, 1),
		policyKey("limits.max_escalations", KindInt, nil, MergeMin, 2),
		policyKey("permissions.read", KindEnum, permission, MergeStrictest, "allow"),
		policyKey("permissions.write", KindEnum, permission, MergeStrictest, "allow"),
		policyKey("permissions.execute", KindEnum, permission, MergeStrictest, "ask"),
		policyKey("permissions.infrastructure", KindEnum, permission, MergeStrictest, "ask"),
		policyKey("permissions.production", KindEnum, permission, MergeStrictest, "deny"),
		policyKey("workspace.additional_directories", KindDirList, nil, MergeIntersection, []string{}),
		policyKey("commands.deny", KindTextList, nil, MergeUnion, []string{}),
		policyKey("network.allowed_hosts", KindHostList, nil, MergeIntersection, []string{}),
		policyKey("mcp.allowed_servers", KindTextList, nil, MergeIntersection, []string{}),
		policyKey("quality.tests_required", KindBool, nil, MergeTrueWins, false),
		policyKey("quality.review_minimum", KindEnum, reviewLevel, MergeMax, "low"),
		policyKey("workflow.required_steps", KindEnumList, steps, MergeUnion, []string{"verify"}),
		policyKey("memory.share_between_projects", KindBool, nil, MergeFalseWins, false),

		prefKey("model", KindEnum, models, prefLayers, "sonnet"),
		prefKey("parallel_agents", KindInt, nil, prefLayers, 3),
		prefKey("topology", KindEnum, []string{"auto", "solo"}, prefLayers, "auto"),
		prefKey("workflow", KindEnum, []string{"adaptive"}, prefLayers, "adaptive"),
		prefKey("tools", KindTextList, nil, prefLayers, []string{}),
		prefKey("language", KindEnum, i18n.Languages, prefLayers, i18n.English),
		prefKey("output_format", KindText, nil, profileTask, "markdown"),
	}
	for role, model := range roleModels {
		keys = append(keys, prefKey("models_by_role."+role, KindEnum, models, prefLayers, model))
	}
	for i := range keys {
		switch keys[i].Path {
		case "permissions.production", "workflow.required_steps":
			if keys[i].Block == BlockPolicy {
				keys[i].Fixed = true
			}
		case "permissions.execute", "workspace.additional_directories", "network.allowed_hosts":
			keys[i].OfProject = true
		}
	}
	return keys
}()

// orgFileOf says which organization file holds each policy group
// (docs/politicas.md, "Esquema YAML con ejemplos").
var orgFileOf = map[string]string{
	"limits":      "policy",
	"memory":      "policy",
	"permissions": "security",
	"commands":    "security",
	"workspace":   "security",
	"network":     "security",
	"mcp":         "security",
	"models":      "models",
	"quality":     "workflows",
	"workflow":    "workflows",
}

// ConventionsOrgFile is the organization file that holds conventions.
const ConventionsOrgFile = "policy"

// Schema returns a copy of the reference table, sorted by block and path.
func Schema() []Key {
	out := make([]Key, len(schema))
	copy(out, schema)
	sort.Slice(out, func(i, j int) bool {
		if out[i].Block != out[j].Block {
			return out[i].Block < out[j].Block
		}
		return out[i].Path < out[j].Path
	})
	return out
}

// Lookup returns the key at block.path.
func Lookup(block, path string) (Key, bool) {
	for _, k := range schema {
		if k.Block == block && k.Path == path {
			return k, true
		}
	}
	return Key{}, false
}

// Defaults returns the product layer: every key with a product value,
// indexed by "block.path". Slices are fresh copies.
func Defaults() map[string]any {
	out := map[string]any{}
	for _, k := range schema {
		if k.Default == nil {
			continue
		}
		v := k.Default
		if s, ok := v.([]string); ok {
			v = append([]string{}, s...)
		}
		out[k.Block+"."+k.Path] = v
	}
	return out
}

// OrgFileFor returns the organization file ("policy", "security", "models"
// or "workflows") that holds the policy group at the start of path.
func OrgFileFor(path string) (string, bool) {
	group, _, _ := strings.Cut(path, ".")
	f, ok := orgFileOf[group]
	return f, ok
}

func (k Key) allows(l Layer) bool {
	for _, x := range k.Layers {
		if x == l {
			return true
		}
	}
	return false
}
