package keymap

import (
	"slices"

	tea "charm.land/bubbletea/v2"
)

type MatchKind int

const (
	MatchNone MatchKind = iota
	MatchAction
	MatchPending
	MatchText
)

// MatchResult is the outcome of feeding one key press to a Matcher. In text
// scopes, Text is typed input the caller must insert before handling the rest
// of the result.
type MatchResult struct {
	Kind    MatchKind
	Action  Action
	Pending []string
	Text    string
}

func noneResult() MatchResult {
	return MatchResult{Kind: MatchNone, Action: ActionNone, Pending: nil, Text: ""}
}

func actionResult(action Action) MatchResult {
	return MatchResult{Kind: MatchAction, Action: action, Pending: nil, Text: ""}
}

func pendingResult(pending []string) MatchResult {
	return MatchResult{
		Kind:    MatchPending,
		Action:  ActionNone,
		Pending: slices.Clone(pending),
		Text:    "",
	}
}

func textResult(text string) MatchResult {
	return MatchResult{Kind: MatchText, Action: ActionNone, Pending: nil, Text: text}
}

// Matcher resolves key presses to actions, tracking partially typed chords.
type Matcher struct {
	km          *Keymap
	lastScope   Scope
	node        *trieNode
	pending     []string
	pendingText string
	inGlobal    bool
}

func NewMatcher(km *Keymap) *Matcher {
	return &Matcher{
		km:          km,
		lastScope:   "",
		node:        nil,
		pending:     nil,
		pendingText: "",
		inGlobal:    false,
	}
}

func (m *Matcher) Reset() {
	m.node = nil
	m.pending = nil
	m.pendingText = ""
	m.inGlobal = false
}

func (m *Matcher) Pending() []string {
	return slices.Clone(m.pending)
}

func (m *Matcher) Feed(scope Scope, msg tea.KeyPressMsg) MatchResult {
	if scope != m.lastScope {
		m.Reset()
		m.lastScope = scope
	}

	key := msg.String()
	if !IsTextScope(scope) {
		return m.step(m.km.tries[scope], key)
	}

	if m.inGlobal {
		return m.step(m.km.tries[ScopeGlobal], key)
	}

	text := printableText(msg)
	root := m.km.tries[scope]

	if m.node == nil {
		return m.feedFreshText(root, key, text)
	}

	if res, ok := m.advanceTextChord(key, text); ok {
		return res
	}

	flushed := m.pendingText
	m.Reset()

	res := m.feedFreshText(root, key, text)

	res.Text = flushed + res.Text
	if res.Kind == MatchNone && res.Text != "" {
		res.Kind = MatchText
	}

	return res
}

func printableText(msg tea.KeyPressMsg) string {
	ignored := tea.ModShift | tea.ModCapsLock | tea.ModNumLock
	if msg.Text != "" && msg.Mod&^ignored == 0 {
		return msg.Text
	}

	return ""
}

func (m *Matcher) step(root *trieNode, key string) MatchResult {
	node := m.node
	if node == nil {
		node = root
	}

	if node == nil {
		m.Reset()

		return noneResult()
	}

	child, ok := node.children[key]
	if !ok {
		m.Reset()

		return noneResult()
	}

	if child.action != ActionNone {
		m.Reset()

		return actionResult(child.action)
	}

	m.pending = append(m.pending, key)
	m.node = child

	return pendingResult(m.pending)
}

func (m *Matcher) advanceTextChord(key string, text string) (MatchResult, bool) {
	child, ok := m.node.children[key]
	if !ok {
		return noneResult(), false
	}

	if child.action != ActionNone {
		m.Reset()

		return actionResult(child.action), true
	}

	m.pending = append(m.pending, key)
	m.pendingText += text
	m.node = child

	return pendingResult(m.pending), true
}

func (m *Matcher) feedFreshText(root *trieNode, key string, text string) MatchResult {
	if child, ok := root.children[key]; ok {
		if child.action != ActionNone {
			return actionResult(child.action)
		}

		m.pending = []string{key}
		m.pendingText = text
		m.node = child

		return pendingResult(m.pending)
	}

	if text != "" {
		return textResult(text)
	}

	res := m.step(m.km.tries[ScopeGlobal], key)
	if res.Kind == MatchPending {
		m.inGlobal = true
	}

	return res
}
