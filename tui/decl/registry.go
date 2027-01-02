package decl

import (
	"fmt"
	"reflect"

	"github.com/yongjohnlee80/golib/decl"
	"github.com/yongjohnlee80/golib/highlight"
	"github.com/yongjohnlee80/golib/parse"
	"github.com/yongjohnlee80/golib/parse/qml"
	"github.com/yongjohnlee80/golib/tui"
	"github.com/yongjohnlee80/golib/tui/widget/core"
	"github.com/yongjohnlee80/golib/tui/widget/files"
)

// Build is everything a builder is handed to make one widget.
//
// It is decl.Construction translated into terms an adapter can use: the
// children arrive as live tui.Components rather than IDs, and the props keep
// their parsed positions so a type error can name the line.
type Build struct {
	// Type is the schema type name being built.
	Type string
	// Pos is where the schema declared this node.
	Pos parse.Position
	// ID is the node's stable identity, "" for an anonymous one; see
	// [decl.Construction.ID].
	ID string
	// Props are the declared properties in document order.
	Props []qml.SpecProp
	// Evaluate a stateless object-property template against the current tree
	// plus values local to one visible model cell.
	Eval func(qml.SpecValue, map[string]qml.SpecValue) (qml.SpecValue, error)
	// Children are this node's children, already built, in declaration order.
	Children []tui.Component
	// ChildAttached holds each child's ATTACHED properties, aligned with
	// Children: `Dock.edge` written on child i is ChildAttached[i]["Dock.edge"].
	// Read it through [Build.Attached].
	ChildAttached []map[string]qml.SpecValue
	// ChildIDs are the children's ids, aligned with Children; "" for one that has none. A component's
	// use has the id written on the use.
	ChildIDs []string
	// SelfAttached holds the attached properties THIS node carries. They are
	// the parent's to act on, but a node may need to read one to face the right
	// way — a MenuBar docked at the bottom opens its dropdowns upwards.
	SelfAttached map[string]qml.SpecValue
	// FocusNominee is the first component in this node's subtree, in document
	// order, whose declaration says `focus: true` — or nil. A container that
	// owns a focus scope hands it to the runtime as where the keyboard starts.
	FocusNominee tui.Component
	// Emitters is one function per distinct signal declared on this node.
	// Calling one runs that signal's handlers under the engine's rules. A
	// builder wires these into the widget — usually at construction, since some
	// widgets accept a callback no other way — and must never invent its own
	// path from a widget event to a handler.
	Emitters map[string]func(args ...qml.SpecValue) error
	// Files is the filesystem file widgets list: the adapter's, set with
	// [WithFileSource]; the local disk when unset.
	Files files.FileSource
	// SourceLanguages is the program's finalized, immutable provider catalog.
	SourceLanguages *highlight.Catalog

	// sink is where [Build.Emitter] sends a handler error. It belongs to the
	// Adapter that made this Build rather than to the package, because two
	// adapters in one process must not share one error destination — and a
	// package-level hook would be exactly the hidden global state this library
	// refuses.
	sink func(error)
	// Overlay is the adapter's WithOverlay host: where a component that opens
	// over the screen ([Overlaid]) goes when no Window gives it one. Nil when
	// the adapter was given none.
	Overlay *core.OverlayHost
	// WindowCollector is the caller's optional minimized-window model.
	WindowCollector core.WindowCollector
	// WindowTarget is an explicitly injected target for this declaration's ID.
	WindowTarget any
	// WindowCore resolves a declared capability widget for separate presentation.
	WindowCore func(string) (*core.WindowCore, bool)
	// highlighters are the adapter's syntax definitions, for SyntaxHighlighter.
	highlighters *highlight.Repository
	// services are the adapter's WithService values, by type: what Service[T] reads.
	services map[reflect.Type]any
	// declared are the properties the type declares, its Ctor and its Setters: the only ones its
	// builder may read ([Build.ReadProps]). Nil when a test calls a builder directly.
	declared map[string]bool

	// asked records every signal the builder asked for an emitter of. A
	// signal the document binds and the builder never asks for is one the
	// widget does not have, and is refused rather than left never to fire.
	asked map[string]bool
	// onAttached keeps a live attached property's receiver on the child's record (OnAttached).
	onAttached func(i int, fn AttachedReceiver)
}

// Emitter returns the emitter for a signal, or a harmless no-op when the schema
// bound nothing to it. A builder wiring `WithOnActivate(b.Emitter("clicked"))`
// therefore does not have to nil-check first, and a widget whose signal the
// schema ignored simply does nothing when fired.
func (b Build) Emitter(signal string) func() {
	b.ask(signal)
	fn := b.Emitters[signal]
	if fn == nil {
		return func() {}
	}
	sink := b.sink
	return func() {
		// A toolkit callback is shaped func() with nowhere to put an error, so
		// the emission's error goes to the adapter's sink. Dropping it is the
		// one handling this design will not defend: a handler that failed
		// would otherwise look exactly like one that did nothing.
		if err := fn(); err != nil && sink != nil {
			sink(err)
		}
	}
}

// EmitterWith is Emitter for a signal with parameters: `accepted(selectedFile)`
// is raised as emit(path). The values are passed in the order the type
// declared its parameters.
func (b Build) EmitterWith(signal string) func(args ...qml.SpecValue) {
	b.ask(signal)
	fn := b.Emitters[signal]
	if fn == nil {
		return func(...qml.SpecValue) {}
	}
	sink := b.sink
	return func(args ...qml.SpecValue) {
		if err := fn(args...); err != nil && sink != nil {
			sink(err)
		}
	}
}

func (b Build) ask(signal string) {
	if b.asked != nil {
		b.asked[signal] = true
	}
}

// Builder constructs one widget from a Build and reports which properties it
// consumed during construction.
//
// Reporting the consumed set is not bookkeeping: the engine applies only the
// rest, because a constructor-consumed property may have no setter or a
// non-idempotent one. A builder that consumes nothing returns a nil or empty
// slice and lets the engine apply everything through Apply.
type Builder func(Build) (tui.Component, []string, error)

// Registry maps schema type names to builders. It is the toolkit-specific half
// of the seam: a different toolkit ships a different registry against the same
// schema.
//
// A Registry is not safe for concurrent modification; register everything
// before the first Mount and it is only read afterwards.
type Registry struct {
	builders map[string]Builder
	// attached are the attaching schemas — `Dock` and its members.
	attached map[string]attachingSchema
	// honours says which containers read which attaching schemas.
	honours map[string]map[string]bool
}

// NewRegistry returns an empty Registry.
func NewRegistry() *Registry {
	return &Registry{builders: map[string]Builder{}}
}

// Register adds a builder for a type name. Registering the same name twice is a
// programming mistake — two builders for one type means one silently wins — so
// it panics at the call that made it, the way a duplicate route would.
func Register(r *Registry, typeName string, b Builder) {
	if b == nil {
		panic("tui/decl.Register: nil builder for " + typeName)
	}
	if _, dup := r.builders[typeName]; dup {
		panic("tui/decl.Register: " + typeName + " is already registered")
	}
	r.builders[typeName] = b
}

// Setter applies one property to a widget of a known type. It is the runtime
// half: everything a builder did not consume at construction flows through
// here.
type Setter func(c tui.Component, v qml.SpecValue) error

var _ decl.Adapter = (*Adapter)(nil)

// WithService gives every builder the service v, of type T, which a builder takes with
// Service[T]: a consumer's own collaborator (a store, a clock, a client) that its types need at
// Build, without decl knowing its type or growing a Build field for it. T is the type the builder
// asks for, so an interface registers as itself: WithService[Clock](sysClock{}). A second service
// of one type replaces the first.
func WithService[T any](v T) Option {
	return func(a *Adapter) {
		if a.services == nil {
			a.services = map[reflect.Type]any{}
		}
		a.services[reflect.TypeFor[T]()] = v
	}
}

// Service is the service of type T the adapter was given (WithService), and whether it was given
// one. A nil service, untyped or typed (tui.NilLike), is one never given.
func Service[T any](b Build) (T, bool) {
	v, ok := b.services[reflect.TypeFor[T]()].(T)
	if !ok || tui.NilLike(v) {
		var zero T
		return zero, false
	}
	return v, true
}

// newBuild is the Build Create hands c's builder: the declaration's own properties, its children,
// and the adapter's collaborators. asked collects the signals the builder wires (Build.Emitter).
func (a *Adapter) newBuild(c decl.Construction, own []qml.SpecProp, attached map[string]qml.SpecValue,
	kids childSet, asked map[string]bool) Build {
	return Build{
		Type:     c.Type,
		Pos:      c.Pos,
		ID:       c.ID,
		Props:    own,
		declared: a.declaredProps(c.Type),
		Eval: func(v qml.SpecValue, locals map[string]qml.SpecValue) (qml.SpecValue, error) {
			if a.tree == nil {
				return qml.SpecValue{}, fmt.Errorf("no tree evaluates a TableView delegate")
			}
			return a.tree.EvaluateWith(v, locals)
		},
		Children:        kids.comps,
		ChildAttached:   kids.attached,
		ChildIDs:        kids.ids,
		SelfAttached:    attached,
		FocusNominee:    kids.nominee,
		Emitters:        c.Emitters,
		Files:           a.files,
		sink:            a.sink,
		Overlay:         a.overlay,
		WindowCollector: a.windowCollector,
		WindowTarget:    a.windowTargets[c.ID],
		WindowCore:      a.windowCoreByID,
		highlighters:    a.highlighters,
		services:        a.services,
		SourceLanguages: a.sourceLanguages,
		asked:           asked,
		onAttached: func(i int, fn AttachedReceiver) {
			if i >= 0 && i < len(c.Children) {
				child := a.nodes[c.Children[i]]
				child.receiver = fn
				a.nodes[c.Children[i]] = child
			}
		},
	}
}
