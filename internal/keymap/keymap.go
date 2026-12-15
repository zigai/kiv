package keymap

import (
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
)

const unboundLabel = "—"

var (
	ErrUnknownScope     = errors.New("unknown scope")
	ErrUnknownAction    = errors.New("unknown action")
	ErrBlankBinding     = errors.New("blank key binding")
	ErrInvalidKey       = errors.New("invalid key")
	ErrDuplicateBinding = errors.New("duplicate binding")
	ErrPrefixConflict   = errors.New("prefix conflict")
)

type ValidationError struct {
	Scope        Scope
	Action       string
	ConflictWith string
	Err          error

	key          string
	conflictKey  string
	conflictBase error
}

func (e ValidationError) Error() string {
	path := "keymap." + string(e.Scope)
	if e.Action != "" {
		path += "." + e.Action
	}

	return path + ": " + e.Err.Error()
}

func (e ValidationError) Unwrap() error {
	return e.Err
}

// FlippedConflict swaps [ValidationError.Action] and [ValidationError.ConflictWith]
// so callers with provenance can attribute a conflict to the overriding action.
func (e ValidationError) FlippedConflict() ValidationError {
	if e.ConflictWith == "" || e.ConflictWith == e.Action || e.conflictBase == nil {
		return e
	}

	return ValidationError{
		Scope:        e.Scope,
		Action:       e.ConflictWith,
		ConflictWith: e.Action,
		Err:          conflictError(e.conflictBase, e.conflictKey, e.key, e.Action, e.Action),
		key:          e.conflictKey,
		conflictKey:  e.key,
		conflictBase: e.conflictBase,
	}
}

type trieNode struct {
	children map[string]*trieNode
	action   Action
}

func newTrieNode() *trieNode {
	return &trieNode{children: map[string]*trieNode{}, action: ActionNone}
}

// Keymap holds validated bindings and the per-scope tries used for matching.
type Keymap struct {
	bindings map[Scope]map[Action][]Sequence
	tries    map[Scope]*trieNode
}

// DefaultBindings returns the default bindings for every action in every scope
// it is valid in. Unbound actions map to an empty, non-nil slice.
func DefaultBindings() map[Scope]map[string][]string {
	out := make(map[Scope]map[string][]string, len(AllScopes()))
	for _, scope := range AllScopes() {
		out[scope] = map[string][]string{}
	}

	for _, spec := range registry {
		for _, scope := range spec.Scopes {
			out[scope][spec.Name] = append([]string{}, spec.Defaults[scope]...)
		}
	}

	return out
}

// Default compiles [DefaultBindings] and panics if they are invalid.
func Default() *Keymap {
	km, errs := Compile(DefaultBindings())
	if len(errs) > 0 {
		panic(fmt.Sprintf("keymap: invalid default bindings: %v", errs))
	}

	return km
}

// Compile validates raw bindings keyed by scope and action name. Actions missing
// from raw are unbound. It returns a nil Keymap when any error is reported.
func Compile(raw map[Scope]map[string][]string) (*Keymap, []ValidationError) {
	errs := unknownScopeErrors(raw)
	bindings := make(map[Scope]map[Action][]Sequence, len(AllScopes()))

	for _, scope := range AllScopes() {
		scopeBindings, scopeErrs := compileScope(scope, raw[scope])
		bindings[scope] = scopeBindings

		errs = append(errs, scopeErrs...)
	}

	if len(errs) > 0 {
		return nil, errs
	}

	tries := make(map[Scope]*trieNode, len(bindings))
	for _, scope := range AllScopes() {
		tries[scope] = buildTrie(scope, bindings)
	}

	return &Keymap{bindings: bindings, tries: tries}, nil
}

func (k *Keymap) Bindings(scope Scope, action Action) []Sequence {
	seqs := k.bindings[scope][action]
	out := make([]Sequence, len(seqs))

	for i, seq := range seqs {
		out[i] = slices.Clone(seq)
	}

	return out
}

func (k *Keymap) FormatBindings(scope Scope, action Action) string {
	seqs := k.bindings[scope][action]
	if len(seqs) == 0 {
		return unboundLabel
	}

	parts := make([]string, len(seqs))
	for i, seq := range seqs {
		parts[i] = seq.String()
	}

	return strings.Join(parts, " / ")
}

func (k *Keymap) FirstBinding(scope Scope, action Action) string {
	seqs := k.bindings[scope][action]
	if len(seqs) == 0 {
		return ""
	}

	return seqs[0].String()
}

func unknownScopeErrors(raw map[Scope]map[string][]string) []ValidationError {
	var errs []ValidationError

	for scope := range raw {
		if !isKnownScope(scope) {
			errs = append(errs, ValidationError{
				Scope:        scope,
				Action:       "",
				ConflictWith: "",
				Err:          fmt.Errorf("%w %q", ErrUnknownScope, string(scope)),
				key:          "",
				conflictKey:  "",
				conflictBase: nil,
			})
		}
	}

	sort.Slice(errs, func(i int, j int) bool { return errs[i].Scope < errs[j].Scope })

	return errs
}

type claim struct {
	key    string
	action string
}

func compileScope(
	scope Scope,
	raw map[string][]string,
) (map[Action][]Sequence, []ValidationError) {
	errs := unknownActionErrors(scope, raw)
	bindings := map[Action][]Sequence{}

	var claims []claim

	for _, spec := range ScopeSpecs(scope) {
		for _, rawKey := range raw[spec.Name] {
			seq, err := ParseSequence(rawKey)
			if err != nil {
				errs = append(
					errs,
					scopeError(scope, spec.Name, fmt.Errorf("binding %q: %w", rawKey, err)),
				)

				continue
			}

			if conflict, ok := findConflict(claims, scope, seq.String(), spec.Name); ok {
				errs = append(errs, conflict)

				continue
			}

			claims = append(claims, claim{key: seq.String(), action: spec.Name})
			bindings[spec.Action] = append(bindings[spec.Action], seq)
		}
	}

	return bindings, errs
}

func scopeError(scope Scope, action string, err error) ValidationError {
	return ValidationError{
		Scope:        scope,
		Action:       action,
		ConflictWith: "",
		Err:          err,
		key:          "",
		conflictKey:  "",
		conflictBase: nil,
	}
}

func unknownActionErrors(scope Scope, raw map[string][]string) []ValidationError {
	var errs []ValidationError

	names := make([]string, 0, len(raw))
	for name := range raw {
		names = append(names, name)
	}

	sort.Strings(names)

	for _, name := range names {
		if _, ok := LookupSpecByName(scope, name); ok {
			continue
		}

		err := fmt.Errorf("%w %q", ErrUnknownAction, name)
		if suggestion := suggestAction(scope, name); suggestion != "" {
			err = fmt.Errorf("%w (did you mean %q?)", err, suggestion)
		}

		errs = append(errs, scopeError(scope, name, err))
	}

	return errs
}

func suggestAction(scope Scope, name string) string {
	best := ""
	bestDistance := max(2, len(name)/3) + 1

	for _, spec := range ScopeSpecs(scope) {
		if d := editDistance(name, spec.Name); d < bestDistance {
			best = spec.Name
			bestDistance = d
		}
	}

	return best
}

func findConflict(
	claims []claim,
	scope Scope,
	key string,
	action string,
) (ValidationError, bool) {
	for _, existing := range claims {
		var sentinel error

		switch {
		case existing.key == key:
			sentinel = ErrDuplicateBinding
		case strings.HasPrefix(existing.key, key+" ") || strings.HasPrefix(key, existing.key+" "):
			sentinel = ErrPrefixConflict
		default:
			continue
		}

		return ValidationError{
			Scope:        scope,
			Action:       action,
			ConflictWith: existing.action,
			Err:          conflictError(sentinel, key, existing.key, existing.action, action),
			key:          key,
			conflictKey:  existing.key,
			conflictBase: sentinel,
		}, true
	}

	return ValidationError{}, false
}

func conflictError(
	sentinel error,
	key string,
	otherKey string,
	otherAction string,
	unbindAction string,
) error {
	if errors.Is(sentinel, ErrDuplicateBinding) {
		return fmt.Errorf(
			"%w: %q is already bound to %q (set %s = [] to unbind)",
			sentinel, key, otherAction, unbindAction,
		)
	}

	return fmt.Errorf(
		"%w: %q overlaps %q bound to %q (set %s = [] to unbind)",
		sentinel, key, otherKey, otherAction, unbindAction,
	)
}

func editDistance(a string, b string) int {
	ra, rb := []rune(a), []rune(b)
	prev := make([]int, len(rb)+1)
	curr := make([]int, len(rb)+1)

	for j := range prev {
		prev[j] = j
	}

	for i := 1; i <= len(ra); i++ {
		curr[0] = i

		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}

			curr[j] = min(prev[j]+1, curr[j-1]+1, prev[j-1]+cost)
		}

		prev, curr = curr, prev
	}

	return prev[len(rb)]
}

func buildTrie(scope Scope, bindings map[Scope]map[Action][]Sequence) *trieNode {
	root := newTrieNode()
	chain := ScopeChain(scope)

	for _, source := range slices.Backward(chain) {
		for _, spec := range ScopeSpecs(source) {
			for _, seq := range bindings[source][spec.Action] {
				root.insert(seq, spec.Action)
			}
		}
	}

	return root
}

func (n *trieNode) insert(seq Sequence, action Action) {
	node := n

	for i, key := range seq {
		child, ok := node.children[key]
		if !ok || i == len(seq)-1 {
			child = newTrieNode()
			node.children[key] = child
		}

		child.action = ActionNone
		if i == len(seq)-1 {
			child.action = action
		}

		node = child
	}
}
