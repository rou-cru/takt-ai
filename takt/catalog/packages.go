package catalog

import (
	"embed"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/rou-cru/takt-ai/takt/model"
	"go.yaml.in/yaml/v4"
)

// assetsFS embeds the whole declarative source tree, so the binary carries its
// catalog and never reads it from an installed workspace.
//
//go:embed all:assets
var assetsFS embed.FS

// AssetFS exposes the single declarative source tree, without its embedding prefix.
func AssetFS() fs.FS { f, _ := fs.Sub(assetsFS, "assets"); return f }

// ContextFiles names the agent context markdown files one agent definition
// references; keeping names instead of bodies lets composition read the files
// the package actually ships.
type ContextFiles struct {
	Persona    string `yaml:"persona"`
	Soul       string `yaml:"soul"`
	Operations string `yaml:"operations"`
}

// AgentGroup is the logical block an agent is listed under, so a listing
// shows the agent where its work belongs rather than where its directory
// sorts.
type AgentGroup string

// AgentGroups lists every group in presentation order, so listings show agents
// in that order and a group outside it is refused.
var AgentGroups = []AgentGroup{"orchestrator", "planning", "building", "testing", "review"}

// AgentDefinition retains references until the target adapter composes its
// prompt. VFS grants are always declared separately by exact instance ID.
type AgentDefinition struct {
	// ID is the agent's stable identifier, the key adapters compose prompts from.
	ID string `yaml:"id"`
	// Instances lists the deployable instances sharing this definition.
	Instances []string `yaml:"instances"`
	// Label is the short name every instance shows where space is scarce,
	// such as the DAG sidebar's completed row.
	Label string `yaml:"label"`
	// DisplayNames names every instance for people, where the id is internal.
	DisplayNames map[string]string `yaml:"display_names"`
	// Group is the logical block the agent belongs to wherever agents are listed.
	Group AgentGroup `yaml:"group"`
	// VFSGrants declares an explicit VFS capability list for every instance ID.
	// Grants never inherit from the definition or role.
	VFSGrants map[string][]model.VFSCapability `yaml:"vfs_capabilities"`
	// Description says when to pick this agent.
	Description string `yaml:"description"`
	// Role is the default role class instances inherit.
	Role model.RoleClass `yaml:"role"`
	// Context names the agent context markdown files composing its prompt.
	Context ContextFiles `yaml:"context"`
	// Skills lists the skill package IDs the agent may use.
	Skills []string `yaml:"skills"`
}

// VFSCapabilities returns the grants declared for this exact instance ID. The
// bool is false when the declaration is missing; no definition or role fallback
// is performed. The returned slice is independent of the catalog's map.
func (a AgentDefinition) VFSCapabilities(instanceID string) ([]model.VFSCapability, bool) {
	capabilities, ok := a.VFSGrants[instanceID]
	if !ok {
		return nil, false
	}
	return slices.Clone(capabilities), true
}

// VFSAuthors lists, sorted, every instance granted VFS writes: the authors
// whose native inspections reserve their read scope. Sorting keeps the list
// stable, so two runs over the same catalog reserve the same scopes.
func (c Catalog) VFSAuthors() []string {
	ids := []string{}
	for _, def := range c.Agents {
		for instance, grants := range def.VFSGrants {
			if slices.Contains(grants, model.VFSCapabilityWrite) {
				ids = append(ids, instance)
			}
		}
	}
	slices.Sort(ids)
	return ids
}

// PackageFile preserves binary bytes and an explicit deployment mode;
// carrying both means deployment writes exactly what the catalog authored,
// executables included.
type PackageFile struct {
	// Path is the slash-separated path inside the catalog source tree.
	Path string
	// Content holds the file's binary bytes, preserved as authored.
	Content []byte
	// Mode is the deployment mode: 0755 only for scripts a skill declares executable.
	Mode fs.FileMode
}

// SkillPackage is one validated skill: its package ID, optional component
// owner, and deployed files. The package is the unit installation deploys, so
// its files and owner travel together.
type SkillPackage struct {
	// ID is the package identifier, also its directory name under skills/.
	ID string
	// Component names the optional selectable component that owns this skill, or empty for core skills.
	Component model.ComponentID
	// Files lists every file deployed for the skill, executables marked.
	Files []PackageFile
}

// SkillActive reports whether a skill belonging to component should be deployed
// and projected for the selected component list. Core skills (empty component)
// are always active.
func SkillActive(component model.ComponentID, selected []model.ComponentID) bool {
	return component == "" || slices.Contains(selected, component)
}

// SkillComponent returns the optional component owning skillID, or empty for core skills.
func (c Catalog) SkillComponent(skillID string) model.ComponentID {
	for _, s := range c.Skills {
		if s.ID == skillID {
			return s.Component
		}
	}
	return ""
}

// ActiveAgentSkills returns def's skill IDs that remain active under selected components.
func (c Catalog) ActiveAgentSkills(def AgentDefinition, selected []model.ComponentID) []string {
	skills := make([]string, 0, len(def.Skills))
	for _, id := range def.Skills {
		if SkillActive(c.SkillComponent(id), selected) {
			skills = append(skills, id)
		}
	}
	return skills
}

// Catalog is the validated declarative content Takt deploys: agent
// definitions, skill packages, and free files shared across agents.
// Everything deployable comes from here, so no installer invents content of
// its own.
type Catalog struct {
	// Agents lists validated agent definitions.
	Agents []AgentDefinition
	// Skills lists validated skill packages with their files.
	Skills []SkillPackage
	// Files lists shared files deployed across agents.
	Files []PackageFile
}

var packageID = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

const (
	// packageFileMode is the checked-in mode assigned to catalog files.
	packageFileMode fs.FileMode = 0o644
	// frontMatterSections is the YAML front-matter delimiter plus body split count.
	frontMatterSections = 3
)

// SkillFileName is the descriptor filename every skill package carries, so
// the loader finds a package's descriptor without guessing.
const SkillFileName = "SKILL.md"

// BaselinePath is the shared prompt prefix every agent composes on top of;
// one shared file keeps every agent's prompt starting from the same rules.
const BaselinePath = "shared/BASELINE.md"

// GuidelinesPath is the shared standing guidelines every OpenCode session
// loads; one path keeps every session loading the same text.
const GuidelinesPath = "shared/GUIDELINES.md"

// LoadPackages loads and validates the embedded declarative catalog, so the
// binary validates exactly the content it ships.
func LoadPackages() (Catalog, error) { return LoadFS(AssetFS()) }

// LoadFS validates the entire package before any deployment can be planned;
// skill executables are declared in frontmatter, not taken from file modes.
func LoadFS(fsys fs.FS) (Catalog, error) {
	files, err := readFiles(fsys)
	if err != nil {
		return Catalog{}, err
	}
	for _, p := range []string{"README.md", BaselinePath} {
		if err := files.require(p); err != nil {
			return Catalog{}, err
		}
	}
	var c Catalog
	if c.Skills, err = loadSkills(fsys, files); err != nil {
		return Catalog{}, err
	}
	if c.Agents, err = loadAgents(fsys, files, c.Skills); err != nil {
		return Catalog{}, err
	}
	for _, p := range files.order {
		c.Files = append(c.Files, files.byPath[p])
	}
	for i := range c.Skills {
		c.Skills[i].Files = files.under("skills/" + c.Skills[i].ID + "/")
	}
	return c, nil
}

// pkgFiles is every regular file of the source tree; order is fs.WalkDir's
// lexical order, independent of map iteration or the source filesystem, so
// deployment stays deterministic.
type pkgFiles struct {
	byPath map[string]PackageFile
	order  []string
}

func readFiles(fsys fs.FS) (pkgFiles, error) {
	files := pkgFiles{byPath: map[string]PackageFile{}}
	err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("catalog file %q is not regular", p)
		}
		b, err := fs.ReadFile(fsys, p)
		if err != nil {
			return err
		}
		files.byPath[p] = PackageFile{Path: p, Content: b, Mode: packageFileMode}
		files.order = append(files.order, p)
		return nil
	})
	return files, err
}

// require fails unless p is a valid catalog path holding non-blank content.
func (files pkgFiles) require(p string) error {
	if !fs.ValidPath(p) || strings.ContainsAny(p, `\:{}`) {
		return fmt.Errorf("invalid catalog path %q", p)
	}
	f, ok := files.byPath[p]
	if !ok || len(strings.TrimSpace(string(f.Content))) == 0 {
		return fmt.Errorf("missing or empty catalog file %q", p)
	}
	return nil
}

// under returns the files below base, with base trimmed from their paths, so
// each path is relative to its package exactly where deployment puts it.
func (files pkgFiles) under(base string) []PackageFile {
	var out []PackageFile
	for _, p := range files.order {
		if strings.HasPrefix(p, base) {
			f := files.byPath[p]
			f.Path = strings.TrimPrefix(p, base)
			out = append(out, f)
		}
	}
	return out
}

// markExecutables sets the executable mode on the scripts a skill declares,
// so the declaration rather than the checked-in mode decides what deploys
// executable.
func (files pkgFiles) markExecutables(base string, executables []string) error {
	for _, executable := range executables {
		if !fs.ValidPath(executable) || !strings.HasPrefix(executable, "scripts/") {
			return fmt.Errorf("invalid executable %q", executable)
		}
		if err := files.require(base + executable); err != nil {
			return err
		}
		f := files.byPath[base+executable]
		f.Mode = 0755
		files.byPath[f.Path] = f
	}
	return nil
}

type skillMeta struct {
	Name        string `yaml:"name"`
	Description string `yaml:"description"`
	Metadata    struct {
		Executables []string          `yaml:"executables"`
		Component   model.ComponentID `yaml:"component"`
	} `yaml:"metadata"`
}

// parseSkillMeta reads the YAML frontmatter of the descriptor at p, so
// executables and component ownership come from the skill itself.
func parseSkillMeta(p string, descriptor []byte) (skillMeta, error) {
	parts := strings.SplitN(string(descriptor), "---", frontMatterSections)
	if len(parts) != 3 || strings.TrimSpace(parts[0]) != "" {
		return skillMeta{}, fmt.Errorf("missing skill frontmatter %q", p)
	}
	var meta skillMeta
	err := yaml.Load([]byte(parts[1]), &meta)
	return meta, err
}

func loadSkills(fsys fs.FS, files pkgFiles) ([]SkillPackage, error) {
	dirs, err := fs.ReadDir(fsys, "skills")
	if err != nil {
		return nil, err
	}
	var skills []SkillPackage
	for _, dir := range dirs {
		id := dir.Name()
		if !dir.IsDir() || !packageID.MatchString(id) {
			return nil, fmt.Errorf("invalid skill package %q", id)
		}
		base := "skills/" + id + "/"
		p := base + SkillFileName
		if err := files.require(p); err != nil {
			return nil, err
		}
		descriptor := files.byPath[p].Content
		meta, err := parseSkillMeta(p, descriptor)
		if err != nil {
			return nil, err
		}
		if strings.TrimSpace(meta.Name) == "" || strings.TrimSpace(meta.Description) == "" {
			return nil, fmt.Errorf("invalid skill identity %q", meta.Name)
		}
		if err := files.markExecutables(base, meta.Metadata.Executables); err != nil {
			return nil, err
		}
		if comp := meta.Metadata.Component; comp != "" {
			if err := validateSkillComponent(id, comp); err != nil {
				return nil, err
			}
		}
		skills = append(skills, SkillPackage{ID: id, Component: meta.Metadata.Component})
	}
	return skills, nil
}

func validateSkillComponent(skillID string, comp model.ComponentID) error {
	manifest, err := LoadCapabilities()
	if err != nil {
		return err
	}
	entry, ok := capByID(manifest, comp)
	if !ok {
		return fmt.Errorf("skill %q references unknown component %q", skillID, comp)
	}
	if entry.Core {
		return fmt.Errorf("skill %q references core component %q", skillID, comp)
	}
	return nil
}

// loadAgents loads every agent definition under agents/, each claiming its
// instance ids exclusively, so two definitions cannot offer the same
// deployable agent.
func loadAgents(fsys fs.FS, files pkgFiles, skills []SkillPackage) ([]AgentDefinition, error) {
	dirs, err := fs.ReadDir(fsys, "agents")
	if err != nil {
		return nil, err
	}
	known := map[string]bool{}
	for _, s := range skills {
		known[s.ID] = true
	}
	instances := map[string]bool{}
	var agents []AgentDefinition
	for _, dir := range dirs {
		if !dir.IsDir() {
			return nil, fmt.Errorf("unexpected agent file %q", dir.Name())
		}
		a, err := loadAgent(files, dir.Name(), known, instances)
		if err != nil {
			return nil, err
		}
		agents = append(agents, a)
	}
	return agents, nil
}

// loadAgent validates the agent in directory id. instances collects the
// instance names claimed so far, which must be unique across agents.
func loadAgent(files pkgFiles, id string, skills, instances map[string]bool) (AgentDefinition, error) {
	var a AgentDefinition
	p := "agents/" + id + "/agent.yaml"
	if err := files.require(p); err != nil {
		return a, err
	}
	if err := yaml.Load(files.byPath[p].Content, &a, yaml.WithKnownFields()); err != nil {
		return a, fmt.Errorf("%s: %w", p, err)
	}
	if !validAgentDefinition(a, id) {
		return a, fmt.Errorf("invalid or duplicate agent definition %q", a.ID)
	}
	if err := model.ValidateRoleClass(a.ID, a.Role); err != nil {
		return a, err
	}
	if err := claimInstances(a, instances); err != nil {
		return a, err
	}
	if err := validateListing(a); err != nil {
		return a, err
	}
	if err := validateVFSCapabilities(a); err != nil {
		return a, err
	}
	if err := files.requireContext(a); err != nil {
		return a, err
	}
	if err := validateSkills(a, skills); err != nil {
		return a, err
	}
	return a, nil
}

// maxAgentLabelWidth bounds an agent label so several still share one row of
// the OpenCode sidebar, whose usable width is 37 columns.
const maxAgentLabelWidth = 8

func validAgentDefinition(a AgentDefinition, id string) bool {
	return a.ID == id && packageID.MatchString(a.ID) && strings.TrimSpace(a.Description) != "" && len(a.Instances) > 0 &&
		packageID.MatchString(a.Label) && len(a.Label) <= maxAgentLabelWidth
}

// claimInstances records a's instance ids and refuses invalid ids and ids
// another agent already claimed, so one instance name always points at one
// definition.
func claimInstances(a AgentDefinition, instances map[string]bool) error {
	for _, instance := range a.Instances {
		if !packageID.MatchString(instance) || instances[instance] {
			return fmt.Errorf("invalid or duplicate agent instance %q", instance)
		}
		instances[instance] = true
	}
	return nil
}

// validateListing requires a known group and a display name for exactly the
// declared instances, so no list ever falls back to an internal id.
func validateListing(a AgentDefinition) error {
	if !slices.Contains(AgentGroups, a.Group) {
		return fmt.Errorf("agent %q: unknown group %q", a.ID, a.Group)
	}
	for name, display := range a.DisplayNames {
		if !slices.Contains(a.Instances, name) {
			return fmt.Errorf("agent %q display names declare undeclared instance %q", a.ID, name)
		}
		if strings.TrimSpace(display) == "" {
			return fmt.Errorf("agent instance %q: empty display name", name)
		}
	}
	for _, instance := range a.Instances {
		if a.DisplayNames[instance] == "" {
			return fmt.Errorf("agent instance %q: missing display name", instance)
		}
	}
	return nil
}

// validateVFSCapabilities requires a known VFS grant for exactly the declared
// instances.
func validateVFSCapabilities(a AgentDefinition) error {
	for instance, capabilities := range a.VFSGrants {
		if !slices.Contains(a.Instances, instance) {
			return fmt.Errorf("agent %q VFS capabilities declare undeclared instance %q", a.ID, instance)
		}
		if capabilities == nil {
			return fmt.Errorf("agent instance %q: VFS capabilities must be an explicit list (use [] for no VFS access)", instance)
		}
		if err := validateVFSCapabilityList(instance, capabilities); err != nil {
			return err
		}
		if err := validateEvaluatorVFS(instance, a.Role, capabilities); err != nil {
			return err
		}
	}
	for _, instance := range a.Instances {
		if _, ok := a.VFSCapabilities(instance); !ok {
			return fmt.Errorf("agent instance %q: missing explicit VFS capability", instance)
		}
	}
	return nil
}

// evaluatorVFS bounds the VFS grants of the role classes that judge or
// critique work (PR-CRW-9, PR-CRW-19): an evaluator never mutates the
// deliverable it evaluates, so neither class may hold a write, delete,
// discard, consolidate, or claim capability.
var evaluatorVFS = map[model.RoleClass][]model.VFSCapability{
	model.RoleVerification:     {model.VFSCapabilityBind, model.VFSCapabilityRead, model.VFSCapabilityInspect, model.VFSCapabilityVerify},
	model.RoleQualityAssurance: {model.VFSCapabilityBind, model.VFSCapabilityRead, model.VFSCapabilityInspect},
}

// validateEvaluatorVFS rejects a grant outside evaluatorVFS for an instance
// of an evaluating role class; other classes are not bounded here.
func validateEvaluatorVFS(instance string, role model.RoleClass, capabilities []model.VFSCapability) error {
	allowed, bounded := evaluatorVFS[role]
	if !bounded {
		return nil
	}
	for _, capability := range capabilities {
		if !slices.Contains(allowed, capability) {
			return fmt.Errorf("agent instance %q: role class %s may not hold VFS capability %q; it may hold only %v", instance, role, capability, allowed)
		}
	}
	return nil
}

// validateVFSCapabilityList rejects an unknown or duplicate capability
// within one instance's granted list.
func validateVFSCapabilityList(instance string, capabilities []model.VFSCapability) error {
	seen := make(map[model.VFSCapability]bool, len(capabilities))
	for _, capability := range capabilities {
		if !capability.Valid() {
			return fmt.Errorf("agent instance %q: unknown VFS capability %q", instance, capability)
		}
		if seen[capability] {
			return fmt.Errorf("agent instance %q: duplicate VFS capability %q", instance, capability)
		}
		seen[capability] = true
	}
	return nil
}

func validateSkills(a AgentDefinition, skills map[string]bool) error {
	for _, skill := range a.Skills {
		if !skills[skill] {
			return fmt.Errorf("agent %q references missing skill %q", a.ID, skill)
		}
	}
	return nil
}

// requireContext checks the agent's declared context files exist inside its
// package; keeping each name inside the package means a definition cannot
// read another's files or escape the source tree.
func (files pkgFiles) requireContext(a AgentDefinition) error {
	if a.Context.Operations == "" {
		return fmt.Errorf("agent %q requires operations", a.ID)
	}
	for _, name := range []string{a.Context.Persona, a.Context.Soul, a.Context.Operations} {
		if name == "" {
			continue
		}
		if !fs.ValidPath(name) {
			return fmt.Errorf("agent %q escapes its package: %q", a.ID, name)
		}
		if err := files.require("agents/" + a.ID + "/" + name); err != nil {
			return err
		}
	}
	return nil
}

// ContextPaths is the declared composition order, not an authority hierarchy.
func (a AgentDefinition) ContextPaths() []string {
	paths := []string{BaselinePath}
	for _, name := range []string{a.Context.Persona, a.Context.Soul, a.Context.Operations} {
		if name != "" {
			paths = append(paths, path.Join("agents", a.ID, name))
		}
	}
	return paths
}

// ComposeText joins this agent's context files (see ContextPaths) into one
// flat prompt body; the fixed order is the composition contract, so an
// adapter never assembles a prompt differently.
func (a AgentDefinition) ComposeText(fsys fs.FS) (string, error) {
	var parts []string
	for _, p := range a.ContextPaths() {
		b, err := fs.ReadFile(fsys, p)
		if err != nil {
			return "", fmt.Errorf("read context file %q for agent %q: %w", p, a.ID, err)
		}
		parts = append(parts, strings.TrimSpace(string(b)))
	}
	return strings.Join(parts, "\n\n"), nil
}
