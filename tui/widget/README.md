# tui/widget

The standard widget suite for `golib/tui`: production-grade components
covering text, collections, layout, overlays, controls, menus, dialogs, and
resizing. Applications compose these primitives and add domain-specific
controllers rather than reimplementing their interaction machinery.

```go
import "github.com/yongjohnlee80/golib/tui/widget/core" // and editor, table, files, htmlview, terminal
```

Dependency footprint: standard library + `golib/tui` + `golib/tui/style` only.

## Where the widgets live

The widgets live in packages of their own. `tui/widget` forwards every name
they export, each marked `Deprecated`, so a program importing it still
compiles; new code imports the package a widget lives in:

| Package              | Holds                                                         |
| -------------------- | ------------------------------------------------------------- |
| `tui/widget/core`    | `Base`, `Box`, the overlays, menus, controls, lists, tabs, windows |
| `tui/widget/editor`  | `Editor` and `EditorCore`, the command line, the Markdown cells |
| `tui/widget/table`   | `Table`, `DataTable` and their sources                        |
| `tui/widget/files`   | the file list, the open and save views, the tree              |
| `tui/widget/htmlview`| the HTML view and its images                                  |
| `tui/widget/terminal`| the PTY terminal and its tabs                                 |

A forwarded type is an alias, so `%T` prints the package it lives in
(`*core.Box`), not `widget`. The names below are the same in either path.

---

## Complete Widget Inventory

| Widget        | Category        | Focusable      | Primary Emitted Events (Bus)                           |
| ------------- | --------------- | -------------- | ------------------------------------------------------ |
| `Button`      | Control         | when enabled   | `tui.ControlActivatedEvent`                            |
| `TextInput`   | Form Input      | yes            | `SubmitEvent`, `ChangeEvent`                           |
| `TextArea`    | Multi-line Text | yes            | `ChangeEvent`                                          |
| `Select[T]`   | Form Input      | yes            | `SelectionChangedEvent`, `OpenedEvent`, `ClosedEvent`  |
| `List[T]`     | Collection      | yes            | `SelectionChangedEvent`, `ActivateEvent`               |
| `Table[T]`    | Collection      | yes (via List) | `SelectionChangedEvent`, `ActivateEvent`               |
| `DataTable`   | Collection      | yes            | — (a `TableCore`'s `TableOnActivate`, `TableOnCursor`) |
| `Tree`        | Navigation      | yes            | `ExpandRequestEvent`, `CollapseEvent`, `ActivateEvent` |
| `Editor`      | Modal Text      | yes            | `ModeChangedEvent`, `YankEvent`                        |
| `BufferView`  | Stream / Pager  | yes (scroll)   | `FollowTailChangedEvent`                               |
| `Tabs`        | Navigation      | yes (bar)      | `TabChangedEvent`                                      |
| `Split`       | Container       | no (panes are) | `SplitResizedEvent`, `SplitZoomEvent`                  |
| `Panes`       | Container       | no (panes are) | `PanesResizedEvent`                                    |
| `Resizable`   | Wrapper         | content only   | `ResizedEvent`                                         |
| `WindowMod`   | Capabilities    | content only   | `WindowChangedEvent`                                   |
| `WindowButtons` | Optional Chrome | its buttons | —                                                     |
| `WindowTaskbar` | Optional Chrome | restore buttons | —                                                 |
| `Float`       | Overlay / Modal | children       | `OverlayDismissedEvent`                                |
| `Modal`       | Dialog          | trap owner     | `OverlayDismissedEvent`                                |
| `Menu`        | Menu / Command  | yes            | `MenuActivatedEvent`, `MenuSelectionChangedEvent`      |
| `MenuBar`     | Menu / Chrome   | no (menu is)   | — (delegates to `Menu`)                                |
| `MenuItem`    | Control         | when enabled   | `tui.ControlActivatedEvent`                            |
| `StatusBar`   | Chrome          | no             | —                                                      |
| `Toasts`      | Overlay / Notice | no            | —                                                      |
| `ProgressBar` | Feedback        | no             | —                                                      |
| `Text`        | Static Display  | no             | —                                                      |
| `FileList`    | File Browsing   | yes (its list) | — (callbacks: `WithOnCursor`, `WithOnFile`, `WithOnDir`) |
| `FilePreview` | File Viewing    | yes (scroll)   | —                                                      |
| `FileOpenView`| Dialog Body     | its parts      | — (a `FileChooser`)                                    |
| `FileSaveView`| Dialog Body     | its parts      | — (a `FileChooser`)                                    |
| `FileFolderView`| Dialog Body   | its parts      | — (a `FileChooser`)                                    |

The bus carries these events to listeners anywhere in the app, a loop turn
after the widget acts. A widget's **owner** hears it directly instead, at once,
through its options: `WithListOnCursor` / `WithListOnActivate` /
`WithListOnContextMenu` (List, Table), `WithTreeOnCursor` / `WithTreeOnExpand` /
`WithTreeOnExpandRequest` / `WithTreeOnActivate`, `WithSelectOnChange`,
`WithTabsOnChange`, `WithOnEdit` / `WithOnSubmit` (TextInput), `WithOnActivate`
(Button). Each runs last at its site, so the owner may change the widget from it.

Every bus event carries `Owner tui.NodeID` as its first field so subscribers can filter by source. Publication is enqueue-only onto the application loop.

---

### Button

The smallest complete interactive widget, and the demonstration that the runtime
carries the interaction burden rather than each widget. It has no pointer
arithmetic, no press/release bookkeeping, no hit-testing and no capture
handling: it implements `tui.Activatable` — `Activate` and `SetArmed` — and the
runtime supplies keyboard, pointer, drag-out-and-back and programmatic
activation identically across every backend.

- A **callback-free Button is activatable, not inert**: activating it succeeds
  and publishes `tui.ControlActivatedEvent`, it simply runs no callback.
- A **disabled Button leaves the focus ring**, and focus is repaired
  synchronously if it held focus when disabled.
- **Pointer policy** is per-widget and inherited; `WithPointerPolicy` may be
  chained onto the constructor before mount and is applied at `Init`.
- **`tui.ActivationAvailability`** is an optional runtime hint that stops the
  gesture recogniser starting a gesture on a control that cannot be activated.
  It never replaces the authorization check, which lives in `Activate` alone.

Styling is an association: a Button holds a `ButtonStyle` it does not own, so one
immutable value can safely dress many Buttons, and its style tokens let the
App's theme decide the rendered colours.

## Window capabilities, separate from appearance

`WindowMod` is a concrete content wrapper with optional move, resize,
maximize/restore, collector minimize/restore and close. It paints nothing and
creates no controls. The shared `WindowCore` also serves native GUI views.

```go
model := core.NewMinimizedWindows()
body := tui.NewFlex(tui.Vertical)
window := core.NewWindowMod(core.NewBox(body, core.WithTitle("Notes")),
    core.WithWindowMove(), core.WithWindowResize(),
    core.WithWindowMaximize(), core.WithWindowMinimize(model),
    core.WithWindowClose(), core.WithWindowLabel("Notes"),
    core.WithWindowKey("notes"),
    core.WithWindowMoveBinding(tui.ModAlt, tui.MouseLeft),
    core.WithWindowResizeBinding(tui.ModAlt, tui.MouseRight))
body.Add(core.NewWindowButtons(window.Core())) // optional appearance
body.AddWeighted(editor.NewEditor(), 1)
float := core.NewFloat(window, core.WithModal(false), core.WithSizeFraction(80, 70))
host.Attach(float)
// Place core.NewWindowTaskbar(model) in the application's layout if wanted.
```

- **Move/resize:** Alt/Option-left/right drag, only for enabled capabilities. On a
  `Capabilities.FrameDrag` backend (golib/gui) a plain left press on the frame its content
  declines works too: row 0 moves, the sides, the bottom and the bottom corners resize, a
  double-click on row 0 toggles maximize (`WindowCore.BeginFrameDrag`), and the resizable
  sides show resize arrows (`FrameShapes`, a `tui.SubtreePointerShaper`).
  There is no move/resize UI. Both bindings are construction options. A desktop
  or terminal may consume a modifier gesture; the library does not rewrite its
  configuration. Keyboard resolvers can return `WindowMoveByAction` or
  `WindowResizeByAction` instead.
- **Cancellation:** Escape reaches the capture owner first, restoring the
  placement checkpoint without sending Escape to content. Matching-button release
  reports one completion; capture loss keeps reached geometry without completion.
- **Placement:** the default enclosing-Float target owns anchors/fractions and
  maximize restoration. `WithWindowTarget` supplies structural `WindowGeometry`,
  `WindowZoom`, `WindowVisibility` or `WindowDismissal` facets for an existing
  layout, including an application's own pane zoom. `WithWindowWorkArea` can
  reserve taskbar space; viewport shrink does not overwrite the saved request.
- **Optional target facets:** `WindowHandles` picks the handle per resize press
  (`HandleAt`) and per keyboard step (`StepHandle`), or refuses either.
  `WindowGesture` is told each drag and step before it applies
  (`GestureBegan`), decides at release whether it completed (`GestureChanged`,
  in place of the rect comparison), and is told of a lost capture
  (`GestureLost`). `WindowChangeHandler` is told each operation the window
  completes, after the owner's `WithWindowChanged`. `Tiles` uses all three; a
  target without them is unchanged.
- **Retarget:** `WindowCore.Retarget(target)` gives a bound core another target
  and probes its facets again, cancelling a drag in flight; the window's state is
  kept, and `Retarget(nil)` gives back the target it had. A tile manager governs
  a window it does not own this way (`Tiles.AddMember`, a `GovernedWindow`). A
  member minimized, closed or never opened (its own window not shown, or not yet
  bound) takes no cells and stays governed.
- **Minimize:** non-modal only, with an explicit collector. Content keeps its
  NodeID, lifetime context, tasks and timers. The model requires no taskbar;
  focus uses ordinary runtime repair, with an optional consumer focus hook.
- **Close:** the default Float is normalized out of retained conceal then hidden,
  not detached; it remains re-showable. Custom/docked owners supply a dismissal
  facet or handler. Old collector descriptors cannot control a reopened mount.
- **Input vs application:** controls call `InvokeInput`, which checks the target
  window's scope. Application `Restore`/`Close` methods may manage windows while
  a modal is open. `WindowChangedEvent.Owner` is per mount; use the optional stable
  `Key` or per-window callback for persistence.
- **GUI appearance:** `gui/widget.WindowButtons` draws circles over the same real
  Button geometry. A custom GUI may invoke the core directly through its own
  controls. GUI `Panel` keeps its legacy title/edge gestures and collapse option,
  but movement, resize and zoom delegate to this shared behavior.

Existing standalone `Resizable` APIs and grips are retained. Capabilities should
be composed on one logical window owner rather than installing two live default
cores on the same Float.

### Compatibility and input changes

GUI Panel's legacy `Movable` and `Resizable` options also enable configurable
Alt/Option drag over content. Its plain title and border drags are the shared frame rule
(`BeginFrameDrag`, on gui's backend), which adds its left side and bottom-left corner. A title-bar or acquired window drag focuses the
content; ordinary unmatched right presses do not. Legacy collapse remains distinct
from collector minimize and restores at a moved collapsed row's new location.

The taskbar coalesces changes with an owner-bound `Context.Update`, outside both
activation and layout, without accumulating timer-cancellation hooks. A model
entry already revealed by its owner is normalized when restored. Close completion
belongs to the originating mount even when its owner re-shows the window inline.

## Architectural Principles

### 1. Loop-Goroutine Ownership & Concurrency Boundaries

All widgets are retained, mutable `tui.Component` implementations living strictly on the loop goroutine. Every widget method is loop-goroutine-only.

**The One Concurrent Exception:** `BufferView.Writer()` returns an `io.Writer` handle that is safe to call from any background goroutine (e.g. streaming `exec.Cmd.Stdout`). It utilizes a bounded semaphore queue to prevent unbounded memory allocation when the loop lags, guarantees ordered delivery, and returns `core.ErrClosed` after unmount. The `BufferView` itself remains loop-owned and deliberately does not implement `io.Writer`.

**Async Tasks:** Background workloads schedule work via `App.Go` addressing the widget's `NodeID`, and results arrive safely on the loop as a typed `tui.TaskResult`.

### 2. Composable Panel Chrome (`Box`)

Widgets remain chrome-free. Any visual panel is wrapped in a `Box`:

```
┌─ [Title] ────────────────────────────────────────────────────────┐
│                                                                  │
│                     Wrapped Child Widget                         │
│                    (List, Table, Editor)                         │
│                                                                  │
└─────────────────────────────────────────────── [Status / Hints] ─┘
```

`Box` embeds the title in the top border and status hints in the bottom border—consuming **zero extra vertical lines**. When the Box or any child holds focus, the border automatically transitions to `style.TokenBorderFocused` (the `lazygit` active-panel highlight for free).

```go
panel := core.NewBox(list,
    core.WithTitle("Tables"),
    core.WithStatus("enter: open | /: filter"))
```

### 3. Base Embedding Contract

Every widget embeds `core.Base` by value, gaining method promotion (`Context`, `NodeID`, `MarkDirty`, `RequestLayout`) without indirection. Go embedding is not virtual dispatch: `Base` never calls template methods, and capability interfaces (`tui.Focusable`, `tui.Container`, `tui.CursorReporter`) are asserted on the outer type.

### 4. Stack Overlays & Floating Windows

Wrap your root layout in an `OverlayHost` once:

```go
root := core.NewOverlayHost(mainLayout)
```

```
┌──────────────────────────────────────────────────────────────────┐
│ [OverlayHost] Layer Stack                                        │
│                                                                  │
│  Layer 3: Ephemeral Popups (Select dropdown options)             │
│           ▲                                                      │
│  Layer 2: Floating Dialogs (Float modal windows)                 │
│           ▲                                                      │
│  Layer 1: Scrim / Dimmer ("░" backdrop dimming)                  │
│           ▲                                                      │
│  Layer 0: Base Application Tree (Flex, Split, Panels)            │
└──────────────────────────────────────────────────────────────────┘
```

- `Select` projects its open options list onto the **nearest enclosing** overlay host, resolved from the component tree — so two hosts in one application each serve only the widgets inside them.
- `Float` attaches via `host.Attach(float)` (and detaches via `host.Detach(float)`) and provides toggleable windows (`Show()` / `Hide()`), focus trapping, background scrimming, and Esc-dismissal. It is the **lower-level** primitive: a positioned, trapping layer around arbitrary content. A shown Float comes forward: `Show` raises it above the other panels (a modal one above the dialogs), without taking the keyboard when it is non-modal; the keyboard entering a non-modal one raises it again.
- `Modal` is the **composed dialog** on the same stack — a card with a title, body and role-carrying buttons, plus the lifecycle a dialog needs. Reach for `Modal` when you want a dialog; reach for `Float` when you want a floating layer and intend to supply the behaviour yourself. See [`Modal`](#modal) below.

---

## Component Guide & Usage Patterns

### Form Controls

#### `TextInput`

Single-line grapheme-addressed editor with selection, horizontal scrolling, placeholder, password masking, validation hooks, and real hardware cursor positioning for IME composition.

```go
input := core.NewTextInput(
    core.WithPlaceholder("Enter database URL..."),
    core.WithValidate(func(val string) error {
        if !strings.HasPrefix(val, "postgres://") {
            return errors.New("must be a postgres URL")
        }
        return nil
    }),
    // Synchronous hook advances focus immediately without bus queue lag:
    core.WithOnSubmit(func(val string) {
        nextField.RequestFocus()
    }),
)
```

#### `TextArea`

Multi-line text editor with soft wrapping (`WrapSoft`) or horizontal scrolling (`WrapNone`), grapheme addressing, selection, and clipboard paste safety. Its placeholder (`WithTextAreaPlaceholder`, or `WithTextAreaPlaceholderMessage` for a catalog message) is drawn muted while it is empty.

```go
area := core.NewTextArea(
    core.WithWrap(core.WrapSoft),
    core.WithTextAreaPlaceholder("Commit message..."),
    core.WithTextAreaStyles(core.TextInputStyles{
        Text: style.New().Foreground(style.TokenForeground),
    }),
)
```

#### `Select[T]`

Dropdown selector with closed-state rendering, filter-as-you-type in the open popup, and asynchronous option loading:

```go
sel := core.NewSelect[string](
    core.WithOptions([]core.SelectItem[string]{
        {Label: "PostgreSQL", Value: "postgres"},
        {Label: "SQLite", Value: "sqlite"},
        {Label: "MySQL", Value: "mysql"},
    }),
    core.WithFilter(true), // filter-as-you-type
    core.WithSelectOnChange[string](func(i int) { useDriver(i) }), // the owner hears a choice at once
)
```

### Collections & Explorers

#### `List[T]`

High-performance virtualized list rendering through the `ListSource[T]` seam. Only visible rows are rendered:

```go
list := core.NewList(
    core.WithItems(users, func(u User) string {
        return fmt.Sprintf("%-20s %s", u.Name, u.Email)
    }),
    core.WithEmptyText("No users found"),
    core.WithListOnActivate[User](func(i int) { openUser(users[i]) }),
)
```

The list's owner hears it directly: `WithListOnCursor[T]` runs when the cursor
moves to a row and `WithListOnActivate[T]` when a row is activated (Enter, a
double click), at once and before the bus hears `SelectionChangedEvent` and
`ActivateEvent`. The bus events are for listeners elsewhere in the app, which a
loop turn later filter on `ev.Owner`. A `Table[T]` takes the same options, and
`WithListOnContextMenu[T]` hears a row's menu request (`SetContextMenu`). A
callback runs last at its site, so it may replace the rows.

The cursor row is a full-width bar, whether its look is a colour or a
reversal. With two lists on screen, set `ListStyles.CursorBlurred`: the cursor
of the list WITHOUT the keyboard takes it, so one bar is bright and the other
dim. Unset, the cursor looks the same either way — which a list whose focus
rests on a delegating wrapper needs, since it cannot see that focus.

A row's context menu is opt-in: `SetContextMenu(true)`. A right press on a row
then moves the cursor there and emits `ContextMenuEvent` for it, at the pointer
in the list's cells; below the rows it emits it for no row (`Index` -1); and
Shift+F10 or the Menu key emits it for the cursor row. The list opens nothing:
its owner does, `NewEditorMenu(owner, nil)` with rows of its own, say. Off, a
right press is not handled, as before.

#### `Table[T]`

Column-structured list with fixed and flex column widths, automatic remainder distribution, and header rendering:

```go
cols := []table.TableColumn[Process]{
    {Title: "PID", Width: 8, Cell: func(p Process) string { return strconv.Itoa(p.PID) }},
    {Title: "USER", Width: 12, Cell: func(p Process) string { return p.User }},
    {Title: "COMMAND", Width: 0, Cell: func(p Process) string { return p.Cmd }}, // 0 = flex column
}

table := table.NewTable(cols)
table.SetItems(processList)
```

#### `Tree`

Hierarchical tree explorer supporting lazy-loaded asynchronous subtrees via generation tokens (`ExpandRequestEvent`), trailing badges, and structural cursor reconciliation:

```go
tree := files.NewTree(
    files.WithRoots(files.NewTreeNode("src", "src/", files.WithBadge("dir"))),
    // A branch opened: load its children off the loop, and give them back on it.
    files.WithTreeOnExpandRequest(func(n *files.TreeNode, gen uint64) {
        go func() {
            kids := fetchSubdir(n.ID())
            app.Update(func() { n.SetChildren(gen, kids) }) // a stale gen is ignored
        }()
    }),
    files.WithTreeOnActivate(func(n *files.TreeNode) { open(n.ID()) }),
)
```

The Tree's owner hears it through `WithTreeOnCursor`, `WithTreeOnExpand`,
`WithTreeOnExpandRequest` and `WithTreeOnActivate`, each at once, with the node.
`SelectionChangedEvent`, `ExpandEvent`, `ExpandRequestEvent` and `ActivateEvent`
reach the bus a loop turn later, for listeners elsewhere.

Enter raises `ActivateEvent` on any row, a branch as well as a leaf, as Qt's
item views emit `activated`; `l`/Right opens a branch and `h`/Left closes it.
A host that decides an activated branch is a folder opens it with
`tree.ToggleExpanded(node)`.

A host that already has a branch's children gives them at once with
`WithKnownChildren`: its function fills the node (`SetChildren(gen, kids)`) and
reports true, and no `ExpandRequestEvent` is sent, so the key after the one that
opened the branch finds its children there. Reporting false sends the request,
as without it.

#### `TableCore` and `DataTable`

A table's behaviour apart from any view, as `EditorCore` is an editor's: `TableCore` shows a
`TableSource`'s rows (`Fields`, `Len`, `Cell`) with a cell cursor, a selection, copying as TSV
(`y`; `yy` the cursor's row), the loaded rows sorted by one or more fields, and Enter
(`TableOnActivate`, given the source row). A source that is a `TablePager` (`More`, `FetchMore`)
is asked for rows while the cursor is within `TableFetchAhead` rows of the end of those loaded,
once until they arrive; a `TableEditor` source can change its cells and shape. `DataTable` is its
terminal view; a view reaches the core through `TableLayout`.

The keys are vim's over a grid (`HandleKey`): counts, h/j/k/l and the arrows, `w`/`b` by field
across rows, `gg`/`G` and `[n]G`, 0/$. A selection runs from an anchor to the cursor, and its kind
(`TableSelectKind`, `Select`, `SelectionKind`, `SelectAll`) says which cells between them it
covers: `v` cells in reading order, `V` whole rows, Ctrl+V a block — the one Ctrl chord the core
takes. A column is a block from the first row to the last. The pointer drives the same selection,
as it drives `EditorCore`'s: `PressAt(p, hit)`, `DragTo`, `EndDrag`, `Dragging`. A press is a
command boundary (a count and a pending `g` drop, a selection ends); a drag over cells selects
them once it leaves the pressed cell, over the row numbers (`TableHitGutter`) whole rows, over the
titles (`TableHitHeader`) whole fields.

The sort (`SortKeys`, `SortedKeys`; `SortBy` is one key, `s` one key up, down, off) orders the
loaded rows as a view, merging rows that arrive later. A source that is `TableKinds` (each cell's
`TableCellKind`: text, NULL, number, bool, JSON) sorts as SQL's ORDER BY with NULLS LAST: numbers
as exact decimals from their literal, never through float64; false before true; mixed kinds by
kind. Without kinds, numbers sort as numbers when both cells are, else as text.
`ParseTableOrder(text, fields)` reads an ORDER BY bar's `field [ASC|DESC], …` (a title, a
`"quoted title"` or a 1-based position) into keys, its `*TableBarError` (the error both bars, ORDER BY and WHERE, return) carrying the byte at
fault; `FormatTableOrder` writes keys back as text it reads.

`TableRowNumbers(true)` numbers the rows in a gutter as wide as the last row's number. `DataTable`
draws the cursor in `Cursor` while it has the keys and `CursorBlurred` (a faint `Cursor` unless
set) once it has not, and `SetMenu(m)` gives it a right-click `EditorMenu`, opened at the pointer
with the selection left as it is; `NewEditorMenu(table, nil)` with `SetRows` is a menu with no
editor core, and `MenuAt` is where it was opened. A pixel layout that tells the gutter apart
implements `TableLayoutHitter` (`HitAt`); one that implements only `TableLayoutPointer` is placed
by `CellAt`, with no gutter, and a press or drag on its header leaves the selection as it is (`CellAt`
names no field it can trust).

```go
core := table.NewTableCore(result, table.TableSortable(true), table.TableRowNumbers(true),
    table.TableOnActivate(func(row int) { open(row) }))
view := table.NewDataTable(core)
keys, err := table.ParseTableOrder(`name, "created at" DESC`, core.Fields())
if err == nil {
    core.SortKeys(keys)
}
```

`TableAt(core, line)` is the Markdown table holding a line of an `EditorCore`'s buffer as a
`TableText`, a source and an editor: `SetCell`, `InsertRow`, `DeleteRow`, `InsertField`,
`DeleteField`, `SetAlign`, `SortBy` and `Format` each rewrite the table, padded and aligned, as one
undo step. `MarkdownTableCells` and `MarkdownDelimiterAligns` are its parser, for a renderer.

**Editing in the table**. On a `TableEditor` source not saying it is read only
(`TableReadOnlySource`), Enter, `i` or F2 opens a field on the cursor's cell (`EditCell`; a
printable key that is no command opens it with that key typed, Space and `:` excepted). The field
is a `TextArea` holding the cell's exact value, newlines and tabs included; a table's one-line cell
shows them as ⏎ and → (`TableCellLine`). In the field Enter keeps and moves down, Tab and
Shift+Tab keep and move across, Alt+Enter types a newline, Ctrl+V then Tab a tab, and Esc drops
(the `tui.tableField` scope); a value kept unchanged writes nothing. `dd` deletes the row and `x`
or Delete empties the cell. A source that is a `TableCommitter` applies a whole edit as one write
(`Commit(TableOp)`: a new row and/or field, then a value: one undo step, nothing written on a
refusal), and only such a source offers `TableAppendEdges` (an empty row and field after the last,
to type into) and `o` (a new row below, inserted when its value is kept). An open edit
(`Editing`) is fenced to its source, the source's revision (`TableRevisioner`) and its source row:
a change under it (an edit elsewhere, an undo, a sort, a filter, a new source, `CancelEdit`) drops
it and tells `TableOnEditDropped`. `TableKeysFirst` is asked for a key the table's commands leave,
while no field is open, before typing opens a cell with it: the host's own action on that key
wins. Shift+wheel and a horizontal wheel scroll the fields (`ScrollFields`). A view draws the
rows the core says (`DrawnRows`, `DrawnRow`: a display row, o's new row not yet inserted, or the
edge row; `DrawnOf` maps a display row to its drawn one), and the open field's text and caret
(`Editing().Field`, `TextArea.Caret`): DataTable in cells, the gui table in pixels.

**Yank, paste, cut, rows and fields.** `y` (and `Copy`) puts the selection, or the cursor's cell,
in a register, then on the clipboard; `yy` the cursor's row. The text is quoted TSV
(`EncodeTableText`; `DecodeTableText` reads it back exactly, its line breaks LF), so a spreadsheet
reads it too. The register is the host's (`TableRegister`: an `EditorCore` is one, and a
`TableDocument` gives its own, so a yank pastes in Raw and in another buffer) or the core's own.
On a `TableCellsCommitter` source (`CommitCells`: many cells, rows and fields in one write, one
undo step, nothing written on a refusal; `TableCSV` is one), `p` and `P` paste the register:
rows yanked with `V` or `yy` as new records after or before the cursor's row, anything else over
the cells from the cursor's (`PasteRegister`, `PasteCells`). A system paste (`PasteEvent`) with no
field open is such a block. A block runs past the last row only in a view of every source row
unsorted and unfiltered; otherwise it is cut off, as fields past the last are, and
`TableOnPasteClipped` hears once. `d` on a selection cuts it at once (a `V` selection's rows
deleted, other cells emptied), `x` on a selection empties it (`Cut`), and `O` opens a row above as
`o` below. `InsertRows`, `InsertFields`, `DeleteRows` and `DeleteFields` act on the cursor or the
selection. A `TableDocument`'s right-click menu has them all, each row showing its key
(`SetMenuRows` adds the host's); a right press outside the selection selects what it was on first.

`NewTableCSV(core, comma)` is a CSV (`,`) or TSV (`\t`) document in an `EditorCore` as such a
source: the first record is the fields, and an edit writes over the bytes of the records it
changes alone, so every gap of blank lines and every other record stays byte for byte. A parse
error (strict quoting: a bare or unterminated quote), a line over 1 MiB or more than 100,000
records makes it read only (`ReadOnly`). `NewTableDocument(core, comma)` is the table as a
`DocumentView`: an `Editor`'s Rendered view (`SetDocumentView`, `SetRenderedDocument`), reading
the core again at each layout. The editor's undo and redo keys (`u`, Ctrl+R, or what its key map
binds them to) undo and redo in the table as in the text.

### Editors & Streaming Viewers

#### `Editor`

Embedded modal Vim-like editor featuring Normal, Insert, Replace, and Visual modes (characters, lines and blocks), a data-driven keymap, Vim's registers (named, numbered, small-delete and clipboard; blockwise from a Visual block), bounded undo ring (64 edit groups, each keeping only the lines it replaced), and escape chord support ("jk"):

```go
editor := editor.NewEditor(editor.WithCore(
    editor.CoreInitialText("package main\n\nfunc main() {\n}\n"),
    editor.CoreEscapeChord("jk"), // jk in Insert mode returns to Normal mode
))

// Unbound Normal-mode keys (like Space) bubble up, enabling app-level leader menus:
```

A right-click menu is opt-in. `WithContextMenu(nil)` gives the stock rows (Undo and Redo when there is an edit to revert or reapply; Copy and Cut on a selection; Paste from the editor's register), opened at the pointer under the nearest `OverlayHost` and closed by Escape, a press outside it, or a chosen row. Pass a builder to supply your own rows; `EditorContextItems` returns the stock ones to extend, and a row runs when its action is an `EditorMenuAction`:

```go
editor := editor.NewEditor(editor.WithContextMenu(func(e *editor.Editor) []core.MenuItemModel {
    return append(editor.EditorContextItems(e), core.NewCommand("upper", "Upper case",
        editor.EditorMenuAction{ID: "upper", Run: func(e *editor.Editor) {
            e.SetValue(strings.ToUpper(e.Core().Value()))
        }}))
}))
```

A Rendered view of a whole document is a `DocumentView` the host gives the editor
(`SetDocumentView`, a `TableDocument` for a CSV file) and turns on for a document
(`SetRenderedDocument`). `SetView(ViewRendered)` shows it in place of the text, the focus moving
into it; `ActToggleRendered` (Ctrl+T unless the keymap moves it) switches the view, from the text
or from the view, which leaves the key. `SetRenderedEnabled(false)` draws the text for a document
that cannot render and keeps the choice (`View`), so the next one that can is drawn Rendered with
no key; `ShownView` is the view drawn. `Mode` is the Vim mode, never the view.

The editor's behaviour is its `EditorCore` (`editor.Core()`), shared with the GUI's `Editor`. It
has the functions a host, a script or an agent edits a document through: positions and ranges;
`Insert`, `Delete`, `Replace` and `Batch` (one undo step); `ReadFrom` / `WriteTo` (`io.Reader`,
`io.Writer`); `Modified` / `MarkSaved`; `Find`, `ReplaceAll` and the active find that `n` / `N`
step through. It also has the command line: `:` opens a **VIM Commands** prompt (Tab completes) that runs `<n>`,
`w`, `q`, `q!`, `wq`, `x`, `find`, `replace` and the host's own commands, also callable as
`RunCommand(line)`. A core shows one `Buffer` at a time (`SetBuffer`), and keeps its cursor in each buffer it has shown. See [EDITOR_CORE.md](EDITOR_CORE.md).

#### `BufferView`

High-throughput append-oriented log pager with ring-bounded scrollback, ANSI SGR color interpretation, follow-tail auto-scrolling, and thread-safe streaming writer:

```go
logs := core.NewBufferView(
    core.WithMaxLines(10000),
    core.WithFollowTail(true),
)

// Pipe command output concurrently from any goroutine:
cmd := exec.CommandContext(ctx, "git", "log", "--color=always")
cmd.Stdout = logs.Writer()
go cmd.Run()
```

### Layout & Containers

#### `Panes`

Several contents in columns, each column one above the other, for parts of one window that come and go. All of them stay mounted; the arrangement says which are shown, and where:

```go
panes := core.NewPanes([]core.Pane{
	{Key: "a", Content: one, Min: tui.Size{W: 20, H: 4}},
	{Key: "b", Content: two, Min: tui.Size{W: 20, H: 4}},
})
err := panes.Arrange(core.Arrangement{
	{Share: 2, Rows: []core.PaneRow{{Key: "a", Share: 1}}},
	{Share: 1, Rows: []core.PaneRow{{Key: "b", Share: 1}}},
})
```

The pointer drags a border as far as the least sizes allow; the release publishes `PanesResizedEvent` with the new shares. An arrangement that has no room (`Fits`) is kept, and the current pane (`SetCurrent`) is shown alone until it has.

#### `Split`

Interactive two-pane divider (horizontal or vertical) with Alt+arrow keyboard resize, mouse drag, deterministic integer division, and zoom toggle (`SplitZoomEvent`):

```go
split := core.NewSplit(core.Horizontal, leftPane, rightPane,
    core.WithRatio(0.3),
    core.WithMinSizes(15, 30),
)

// Zoom a pane to full screen:
split.Zoom(core.PaneA)
split.Zoom(core.PaneNone) // restore both panes and the ratio
```

The divider runs on a **pointer capture** and a named action vocabulary —
the **shared** resize vocabulary — `ResizeBeginAction`, `ResizeUpdateAction`,
`ResizeStepAction`, `ResizeSetAction`, `ResizeEndAction`, `ResizeCancelAction` —
so a drag keeps receiving motion and its own release once the pointer has left
the Split's rect, and the keyboard and the mouse reach one implementation. The
same vocabulary drives `Resizable`: a consumer binding a key to a resize action
need not know which widget will answer it. A Split picks the divider handle for
its own axis (`HandleVerticalDivider` for a horizontal split) and ignores the
other. Alt-arrows step along the split's **own axis** only: `Alt+Left` on a
vertical split is a different gesture, not a smaller step, and consuming it
would swallow a binding the application may want. `WithSplitResizeStep` sets how
far one step moves and in what unit; `WithSplitDividerGlyphs` sets the line
characters; `WithPointerPolicy` disables the pointer path without touching the
keyboard one.

**Geometry truth.** What was asked for and what is on screen are different
questions, and `Split` answers them separately:

| Method             | Answers                                                       |
| ------------------ | ------------------------------------------------------------- |
| `RequestedRatio()` | the last explicit request, unclamped — **this is what to persist** |
| `Ratio()`          | the effective division, as the last commit stored it           |
| `Cells()`          | the same answer in integers, plus whether a layout has committed |

Persisting the effective value is the bug this prevents: a split clamped by a
min size on a narrow terminal would save the clamp, and every restore at that
width would walk the divider a little further.

`SetRatio` records a request, clamps nothing, and publishes nothing
synchronously. `SplitResizedEvent` comes from the **commit phase**
(`tui.Context.AfterLayout`) and carries `Ratio`, `ACells` and `BCells` — the
division actually reached. The timing is exact: nothing on the first layout; one
event when the cells move, including when a terminal resize moved them and
nobody called a setter; and nothing at all for a request that changes no cells,
however far the pointer travelled. Escape cancels a drag back to the **request**
in force when it began, while a capture the *runtime* revokes is not a
cancellation — the division reached stands and only the gesture ends.

#### `Resizable`

A wrapper, not a capability: anything can be made resizable without knowing it
is. `Resizable` **sizes one box**, whereas a `Split` divider **redistributes one
shared extent** between two panes — expressing the second as the first would
make every pane's minimum a negotiation with its sibling through a wrapper that
cannot see it.

```go
box := core.NewResizable(core.NewBox(tree, core.WithTitle("Files")),
    core.WithMinSize(tui.Size{W: 12, H: 4}),
    core.WithMaxSize(tui.Size{W: 60, H: 30}),
    core.WithHandles(core.HandleBottomRight, core.HandleRight),
    core.WithResizeStep(5, core.StepPercent),
)
```

`SizeMode()` reports which of two modes it is in. `SizeAuto` tracks the child's
intrinsic size on *every* pass — continuous, not a one-shot adoption — while
`SizeExplicit` holds a request that `SetSize` records and `RequestedSize`
reports. `Size()` is what the wrapper actually reached; the two differ whenever a
parent, a min or a max had something to say, and a `Resizable` inside a
fixed-rect `Float` reports the truth rather than being a special case.

Each handle in `WithHandles` is a real component, so the runtime hit-tests,
styles and captures it. **Neither the grips nor the wrapper are tab stops** —
wrapping arbitrary content changes Tab order in no way. Keyboard resizing works
by bubbling: an unhandled `Shift`-arrow from a focused descendant meets the
wrapper's resolver on its way up. Content with nothing focusable inside it, or
content that consumes those keys itself (an `Editor` or `TextArea` uses them for
selection), drives resizing through the grips, through `Context.DoAction`, or
from a focus owner of its own. `WithHandlePlacement` chooses whether a grip costs
the child a cell (`PlacementReserve`) or paints over its edge
(`PlacementOverlay`), and a grip that will not fit is dropped for the frame
rather than shrinking the child to make room for its own affordance.

Every resize action resolves on the **wrapper**, so a `Resizable` with its
pointer disabled resizes identically from the keyboard. Reserve placement is
**directional**: the band comes off the side each handle is on and the child is
offset accordingly, so a top-left grip never sits on the child's first cell. A
grip whose own rectangle will not fit is dropped for the frame, which is why
`WithHandleGlyph` rejects anything but a single grapheme of display width one or
two at construction — a wide glyph in a one-column rect renders nothing, and an
invisible affordance is worse than none. `ResizedEvent` follows the same
commit-phase timing rules as `SplitResizedEvent` above.

#### `Menu`, `MenuBar` and `MenuItem`

A `Menu` owns a **model** and paints it. Rows are `MenuItemModel` *values*, not
mounted children:

```go
// The dispatch table is the application's; the Menu only needs a function.
commands := map[tui.ActionID]func() bool{
    "file.new": editor.NewFile,
    "app.quit": app.Quit,
}

menu := core.NewMenu(
    core.WithActionExecutor(func(inv tui.ActionInvocation) bool {
        run, ok := commands[inv.Action.ActionID()]
        if !ok {
            return false // unhandled: the menu stays open
        }
        return run()
    }))

if err := menu.SetModel([]core.MenuItemModel{
    core.NewSubmenu("file", "File", []core.MenuItemModel{
        core.NewCommand("new", "New", NewFileAction{}),
        core.NewSeparator("s1"),
        core.NewCheck("wrap", "Wrap lines", ToggleWrapAction{}),
    }),
    core.NewCommand("quit", "Quit", QuitAction{}),
}); err != nil {
    return err
}

// Optional: lay the root level along an edge. The bar wraps a Menu that
// already exists.
bar := core.NewMenuBar(menu, core.WithBarPlacement(core.BarPlacementTop))

// A Menu's levels are anchored overlay layers, so whichever of the two is
// mounted must sit inside an OverlayHost.
root := core.NewOverlayHost(bar)
```

This arrangement is compile-checked as `ExampleNewMenu` in
`tui/widget/example_menu_test.go`, so it cannot drift from the public API.

**The nearest enclosing `OverlayHost` holds the levels**, and opening one is a
*synchronous transaction* against that one host: resolve it, check the anchor,
mount, and only then record the level. `Open` returns the host's error — with no
host above it, an error matching `ErrAnchorUnusable` rather than silence. Two
sibling hosts each serve their own menus, and a host nested inside another serves
the menus inside it.

**Closing is synchronous too**, whoever causes it. A level *is* a mounted popup,
so the Menu learns it is gone from that popup's own unmount rather than from a
bus event delivered later — an application can `CloseAnchored` and reopen the row
in the same update and get a popup, where a Menu reconciling on the program lane
would still be counting the level it had just lost and would treat the reopen as
a duplicate. Three things close a level and one mechanism covers all three: a row
that stops being a visible, enabled submenu; the host's anchor-loss commit when
the row is no longer laid out; and an explicit `host.CloseAnchored`.
`OverlayDismissedEvent` is still published, for observers rather than for this.
Unmounting the Menu closes every level it owns — the levels are the host's
children, so nothing else would.

**A clipped row is not a row**, and that is one set of rows rather than three. A
row outside the rect the Menu's parent allowed declares no anchor region, gets no
hit rectangle, and is not painted — so it cannot be clicked, cannot be opened,
and never reaches a consumer's `RowRenderer`.

**The renderer seam.** `RowRenderer` is handed a `RowView` and a `RowState`
whose four flags — `Selected`, `Armed`, `Focused`, `Open` — are *independent*.
That is what lets a custom painter distinguish a selected row that owns the open
submenu from one that does not, or draw the selection faintly while the menu has
lost focus. Disabled is deliberately absent: it is derivable from `RowView`
(`Enabled`, and the kind for a separator), and a flag duplicating a value in the
same call is a second copy of one fact.

**The model.** `ItemKind` is deliberately **closed** — Command, Submenu,
Separator, Check, Radio. A new kind would need a switch edit or a polymorphic
row seam, so the package ships the seam instead: `RowRenderer` for appearance,
`Action` for behaviour. A zero `MenuItemModel` is inert (disabled, invisible), so
a half-filled row shows nothing rather than appearing as a blank clickable entry.

`ItemID`s are unique **recursively**, across every level — every operation names
a row by ID alone. `SetModel` returns an error matching both
`ErrInvalidMenuModel` and a specific sentinel, and on error *nothing* changes.
The model is a value on both sides: `SetModel` deep-copies and `Model()` returns
a copy.

**Activation** is state → action → close. A check toggles before its action runs;
a radio also clears its group at any depth. The menu closes **only when the
action was handled**, because a command that could not run must not look like one
that did. `MenuActivatedEvent` fires exactly once per activation *including* when
it was not handled, and says which. Rows need their own event because
`tui.ControlActivatedEvent` identifies a node, and every row of one menu shares
it.

**Keys follow the layout.** A vertical menu steps with Up/Down and opens to the
side; a `MenuBar` steps with Left/Right and opens away from its edge. Escape
closes every level, Left closes the deepest and returns the selection to the row
that opened it, Enter and Space activate, and a row's `Hotkey` activates it from
anywhere in the level. Everything the pointer can do, the keyboard can do.

**`MenuBar` is a placement shell**, not a parallel widget: model, selection and
open/close all stay on the `Menu` and are reached through `bar.Menu()`. It does
not position itself — put it at the bottom of the screen by putting it at the
bottom of the layout that owns it. `BarPlacement` decides orientation and drop
direction, and it applies for exactly as long as the bar is **mounted**:
constructing a bar changes nothing about the Menu, and a Menu taken out of a bar
is a vertical menu again.

**`MenuItem` is the standalone leaf** — a mountable, focusable control for
ordinary layouts. `MenuItemModel` is inert data a `Menu` owns; `MenuItem` is a
node, so the runtime arms it and it emits `tui.ControlActivatedEvent`.

**Hotkey look.** A row's mnemonic is underlined by default. `MenuStyle.WithHotkey`
gives it a look of its own — the red access keys of a 1990s IDE — merged over
the row's, so a coloured hotkey keeps the selected row's background:

```go
st := core.NewMenuStyle(surface, selected).
    WithHotkey(style.New().Foreground(style.RGB(0xaa, 0, 0)).Underline(true))
menu := core.NewMenu(core.WithMenuStyle(st))
```

#### `Modal`

The composed dialog. `Modal` fills its host, traps focus, and places a card
carrying a title, your body content and a row of buttons:

```go
host := core.NewOverlayHost(appRoot) // once, wrapping the whole UI

ok := core.NewButton("Save", core.WithRole(core.ButtonRoleAccept),
    core.WithDefault(true), core.WithOnActivate(func() { save() }))
no := core.NewButton("Cancel", core.WithRole(core.ButtonRoleReject))

dlg := core.NewModal(core.NewText("Save your changes?"),
    core.WithModalTitle("Unsaved work"),
    core.WithButtons(no, ok),
    core.WithOnDismiss(func(r core.DismissReason) { log(r) }))

if err := dlg.Open(host); err != nil { /* … */ } // loop goroutine
```

**Answers.** A button declares what it MEANS, Qt's `QDialogButtonBox` roles, and
the dialog answers for it after the button's own callback:
`ButtonRoleAccept` dismisses with `DismissAccept` (through `WithAcceptGate`, when
there is one), `ButtonRoleReject` with `DismissCancel`, and
`ButtonRoleDestructive` with `DismissDiscard`. `ButtonRoleAction`, the zero value,
answers nothing, and the dialog stays. **Enter is the dialog's:** its buttons
leave Enter unclaimed, and the dialog presses its default button
(`WithDefault`, at most one), or nothing when it has none, so an irreversible
answer is never one stray Enter away. Space presses the focused button. The QML
layer declares these same roles and defaults; it adds no rule of its own.

**Structure.** `WithModalRule(true)` draws a line across the card between the
message and the buttons, joined to the frame. `WithModalFooter(text)` puts a
faded help line under the buttons, and `SetFooter` changes it — for a dialog
whose keys depend on where the keyboard is inside it. The buttons stay the
card's, so their mnemonics keep working; `WithButtonAlign(core.ButtonsRight)`
moves them to the right.

**Lifecycle.** `Open` mounts the dialog on top and moves focus into it *before
returning*, so no input reaches the covered UI in between. Reopening an open
dialog returns `ErrModalAlreadyOpen` and changes nothing; a dialog whose tree
cannot be mounted returns `ErrModalNotMountable` and leaves the host untouched.
`Dismiss` is idempotent, publishing exactly one `OverlayDismissedEvent` per
closure with a typed `DismissReason`.

**Ordering.** The dialog leaves the tree *before* the `WithOnDismiss` callback
runs, and the event is published after it — which is what makes reopening the
same dialog from its own callback ordinary rather than a double-mount panic.

**Dismiss keys.** Escape always closes a dialog. A terminal application usually
has a second dismiss key, and a `Modal` traps focus and swallows it, so declare
it:

```go
dlg := core.NewModal(body,
    core.WithModalTitle("Certificate"),
    core.WithButtons(ok),
    core.WithModalDismissKeys('q'))
```

**Empty by default**, and host-owned: only the application knows which of its
dialogs a reader navigates and which take typed input — a `q` that closes the
dialog is a `q` nobody can type into it. Modified keys are never dismiss keys
(Ctrl-Q is not `q`).

A configured key is an **escape equivalent in full**: it resolves through the
same path, so a dialog with a `ButtonRoleReject` button has that button
*activated*, and the closure reports `DismissEscape` — the reason names the
intention, not the physical key.

**Key precedence**, highest first:

| | wins because |
| --- | --- |
| a focused control that consumes the key | the runtime offers it there first, so a text input keeps its letter |
| an enabled button's mnemonic | a declared key is specific intent |
| a host dismiss key | the application asked for it |
| a navigation alias (arrows, and `hjkl` under `WithModalVimNavigation`) | a convenience, and the most easily shadowed |

**Focus.** Focus starts on the body's first control in Tab order that takes
it, else the enabled default button, else the first enabled button, else the
`Modal` node itself — the last case keeps Escape reachable when every control is
disabled. So an input dialog starts in its first field, and a message on its
default button: a focused button claims Enter, so a Yes/No defaulting to No
answers Enter with No. A message with no default, or a disabled one, starts on
its first enabled button. The default button answers Enter the focused control
leaves unclaimed (a field after it submits; never a Select or a list, which use
Enter). When focus has to move (the
focused control is disabled or removed) it goes by the same rule; while the
focused control can still hold it, it stays. `SelectedButton()` reports the
focused button's index, or `-1` when the dialog itself holds focus.

**Escape** resolves the **Reject role**, never a label or a position. With a
Reject-role button it activates it through the runtime — publishing the same
`tui.ControlActivatedEvent` a click would, with keyboard provenance — then
dismisses with `DismissCancel`; otherwise `DismissEscape`.

**Stacking** is LIFO and owned by the host. Only the topmost dialog dims the
background, and dismissing one that is not on top closes everything above it
first, each with reason `DismissReplaced`. `host.TopModal()` reports the current
one.

**At runtime,** `SetButtons` validates the whole list before changing anything —
no nil entries, no repeated `*Button`, nothing mounted elsewhere, at most one
default and one Reject — and returns an error matching both
`ErrInvalidButtonList` and the specific sentinel. Accepted, it reconciles in one
batch and *moves* retained buttons rather than remounting them, so identity and
focus survive a reorder. `WithPointerPolicy` covers the whole dialog subtree;
`WithStyle` restyles the live card and its backdrop together.

**Keyboard parity.** Tab and Shift-Tab cycle the dialog's buttons and stop at
its edges, Space activates the focused one, Enter the default, Escape resolves
the Reject role, and
focus returns where it came from on close. A dialog with the pointer disabled
stays fully operable; no control is reachable only by clicking.

#### `Float`

Floating window for modal dialogs and alert popups, supporting focus trapping, background scrimming (`░`), and percentage-based sizing:

```go
modal := core.NewFloat(
    core.NewBox(confirmForm, core.WithTitle("Confirm Delete")),
    core.WithModal(true),
    core.WithDimBackground(true),
    core.WithSizeFraction(50, 40), // 50% width, 40% height of terminal
)
host.Attach(modal)

// Display modal:
modal.Show() // Esc dismisses and restores previous focus
```

Its anchor places the content: an alignment (`Center`, `TopLeft`, … `BottomRight`), `AtRect(r)`
at a rectangle in cells (kept inside the overlay area, with or without a `WindowMod` in the float), or `AtFraction(x, y, w, h)` at a rectangle in percent of the overlay
area, which keeps its proportions when the area is resized. `FractionRect` is where an
`AtFraction` lands in an area, `FractionOf` turns a rectangle back into percentages, and
`Float.Area()` is the area the float last laid out in, to convert against.

### File widgets

Composed, not written once per dialog, and PLATFORM-INDEPENDENT — they reach
files only through `io/fs`:

| widget | is |
| --- | --- |
| `FileList` | the base: a folder, `..` first, then folders, then files; Enter goes into a folder |
| `FilePreview` | a file's text, framed and read-only — a tab stop the keyboard scrolls through |
| `FileOpenView` | the picker's layout: the fields (`WithFileViewFields`) over a `FileList` in the left column, a `FilePreview` on the right unless `WithFileViewPreview(false)`; Ctrl+h/j/k/l move between the parts |
| `FileSaveView` | a `FileOpenView` with a name field at the top of its left column — the same listing, not a second one |
| `FileFolderView` | a `FileOpenView` with a path field at the top of its left column: it follows the listing, a path typed in it lists that folder, and the folder chosen is the field's |

```go
view := files.NewFileOpenView(
    files.WithFileViewSource(files.LocalFiles()),       // or any fs.FS
    files.WithFileViewDir("/home/me/notes"),
    files.WithOnChoose(func() { open(view.Selected()) }),
)
```

Every view is a `FileChooser` — `Confirm`, `Selected`, `Dir`/`SetDir`,
`Select`, `FocusInitial`, `Hint` — which is all a dialog needs of either.
`Confirm` is the one decision: a folder is not a choice, and confirming one
goes into it.

A **`FileSource`** is an `fs.FS` and the root its paths are written under: `"/"`
for `LocalFiles()`, `"sftp://host/"` for a remote store. Every path the widgets
report or accept is in that rooted form, so a local view hands a host an
ordinary absolute path. An `fs.FS` is read on the loop. `Async` reads it off
the loop, and a `vfs.FS` in `VFS` is always read off it. `FilePaneStyles` dresses every pane alike: the surface,
the list cursor bright (`Cursor`) and dim (`CursorBlurred`), the frame without and
with the keyboard, and the `Gap` between panes, which takes the colour of what
holds them.

Styled after autodb's workspace modal: each pane framed and padded, its title
elided from the LEFT (the end of a path tells folders apart), and the frame lit
while the keyboard is inside it.

### Application Chrome & Indicators

#### `StatusBar`

One-line docked footer bar with left, center, and right segments. Truncation priority is center-first, then left, preserving critical right-hand keybinding hints:

```go
bar := core.NewStatusBar()
bar.SetLeft("NORMAL")
bar.SetCenter("main.go")
bar.SetRight("utf-8 | 12:45 | ?: help")
```

#### `Toasts`

Notifications stacked in a corner over the page, each a box with its message and its age ("now", "15s ago"). Up to three show (WithToastMax); the rest wait and show in order, their age counted from when they were posted. A finished toast lingers (WithToastLinger, default 3s); an ongoing one (a task's progress) stays until it is posted finished or Done, and a post with the same ID updates it in place. WithToastMargin keeps a status line under the stack clear. It is a Float's content: attach its Float to the OverlayHost (a decl program's is `Program.Overlay()`):

```go
toasts := core.NewToasts(core.WithToastMargin(1)) // bottom right, over the status line
host.Attach(toasts.Float())
toasts.Post(core.Toast{Text: "saved notes/plan.md"})
toasts.Post(core.Toast{ID: "embed", Text: "embedding 612/1000", Ongoing: true})
toasts.Done("embed") // lingers, then goes
```

A toast only tells, and the pointer passes through it to what is beneath. One with `OnClick` takes a click on its card and runs it (AutoDoc opens its notification history): `toasts.Post(core.Toast{Text: "saved", OnClick: openHistory})`. This is hit-testing's containment, Qt's `QQuickItem::contains`: a component that is a `tui.PointerContainer` says which of its points it holds (`ContainsPointer`), and the pointer goes on beneath the rest. A `Float`, and a non-modal float's layer, hold none, so an always-shown overlay never takes the clicks meant for the application under it; a modal float's layer holds them all, as the backdrop.

#### `ProgressBar`

Determinate progress bar (with sub-cell 1/8th block precision), sweeping indeterminate block, or single-cell spinner. Employs zero-wakeup idle timers:

```go
progress := core.NewProgressBar()
progress.SetProgress(0.75) // determinate 75%

// Or switch to indeterminate spinner:
progress.SetIndeterminate()
```

---

## Real-World Composition Example

Here is how these widgets combine to build a complete master-detail development workspace:

```go
func NewDevWorkspace(app *tui.App) tui.Component {
    // 1. File tree navigation
    tree := files.NewTree(files.NewTreeNode("root", "my-project"))
    leftPanel := core.NewBox(tree, core.WithTitle("Files"))

    // 2. Code editor and build output split
    editor := editor.NewEditor(editor.WithCore(editor.CoreEscapeChord("jk")))
    editorBox := core.NewBox(editor, core.WithTitle("Editor"))

    logs := core.NewBufferView(core.WithFollowTail(true))
    logsBox := core.NewBox(logs, core.WithTitle("Build Output"))

    rightSplit := core.NewSplit(core.Vertical, editorBox, logsBox,
        core.WithRatio(0.7))

    // 3. Main master-detail split
    mainSplit := core.NewSplit(core.Horizontal, leftPanel, rightSplit,
        core.WithRatio(0.25))

    // 4. Status bar footer
    status := core.NewStatusBar()
    status.SetLeft("Git: main")
    status.SetRight("Ctrl+Q: Quit | Space: Leader")

    body := tui.NewFlex(tui.FlexVertical).
        Add(mainSplit, tui.FlexItem{Flex: 1}).
        Add(status, tui.FlexItem{Fixed: 1})

    // 5. Wrap root in OverlayHost to host modals and popups
    return core.NewOverlayHost(body)
}
```
