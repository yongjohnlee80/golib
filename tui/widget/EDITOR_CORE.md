# The editor core functions

`EditorCore` is the behaviour behind every golib editor: the text, the cursor, the modes and keys,
undo, the register, the selection and the highlighting. The terminal `Editor` (cells) and the GUI
`Editor` (`gui/widget`, pixels) each hold one and draw it. What it does is therefore the same in
both views, and the same for whoever drives it: the user's keys, the host program, a script, or
an AI agent working on the document beside the user.

This page covers the functions a program builds on. Each one is a method on `*EditorCore`; both
editors hand theirs out with `Core()`.

```go
core := editor.Core() // *editor.EditorCore, the terminal's or the GUI's
```

Every function runs on the UI loop goroutine, as all widget state does. From another goroutine,
post the work to the loop: `Program.Post`, or a `tui.TaskResult`.

## Positions

Positions are in the buffer, never in cells or pixels:

```go
type TextPos struct{ Line, Col int }  // Line from 0; Col in grapheme clusters from 0
type TextRange struct{ From, To TextPos } // From included, To not; line breaks inside count
```

A column counts **grapheme clusters**, the unit the cursor moves in. `é` written as `e` plus a
combining accent is one column. Every function clamps what it is given: a column past a line's
end is its end, and a line past the last is the last. A range given backwards is put in order.

| Function | Does |
|---|---|
| `Cursor() TextPos` / `SetCursor(p)` | where the cursor is; move it (and reveal it) |
| `Line() (row, col)` / `SetLine(row, col)` | the same, as two ints |
| `LineCount() int`, `LineAt(i) string`, `Lines() []string` | read lines (`Lines` is a copy) |
| `Value() string` | the whole text, lines joined by `\n` |
| `TextIn(r TextRange) string` | the text of a range |
| `Select(r)` / `Unselect()` / `Selection() (TextRange, bool)` | show a range as the Visual selection; leave it; read it |

## Edits

```go
end, err := core.Insert(editor.TextPos{Line: 3, Col: 0}, "## Notes\n")
err = core.Delete(editor.TextRange{From: a, To: b})
end, err = core.Replace(r, "new text")
```

- `Insert` puts text at a position. `\n`, `\r\n` and `\r` all split lines. It returns the position
  just after the text, which is also where the cursor now is.
- `Delete` removes a range. The cursor goes to where the range began.
- `Replace` is a delete and an insert in one undo step.
- An edit leaves any selection first, since its anchor would not survive the change.
- On a read-only core (`SetReadOnly(true)`) every edit returns `ErrReadOnly` and changes nothing.

Each edit is **one undo step and one `ChangeEvent`** (published only while the bus has a `ChangeEvent` subscriber: with none, the event and its whole-text value are skipped), and the `CoreOnChange` listener runs once.
`Batch` makes several edits one of each:

```go
err := core.Batch(func() error {
	for _, r := range rows {
		if _, err := core.Insert(core.Cursor(), r+"\n"); err != nil {
			return err
		}
	}
	return nil
})
```

- One `u` undoes the whole batch.
- Batches nest; the outermost one sends the change.
- An error from the function is returned, and the edits made before it stay (an undo reverts them).
- A batch that makes no edit leaves no undo step and sends no change.

Every command and every script edit should run inside a `Batch`. The command line already runs
each command in one.

## Reading and writing: `io.Reader`, `io.Writer`

```go
f, _ := os.Open(path)
_, err := core.ReadFrom(f) // io.ReaderFrom: the document becomes the file's text
...
var buf bytes.Buffer
_, err = core.WriteTo(&buf) // io.WriterTo: the text, lines joined by "\n"
```

- `ReadFrom` reads to EOF and replaces the document, as `SetValue` does: undo history is cleared,
  the cursor goes to the start, and the document is unmodified. A read error leaves the document
  as it was.
- `WriteTo` writes the text with no newline added at the end. It does not mark the document saved,
  because a writer need not be the document's file: the host calls `MarkSaved` once the file is
  written.

## Modified state

```go
core.Modified() // the text differs from the last saved one
core.MarkSaved() // record the text as saved: call it after a successful write
core.Revision()  // names the text as it is now
```

Every edit gives the text a new revision, and `Modified` compares it with the revision `MarkSaved`
recorded. An undo restores the revision the text had, so undoing back to the saved text reads as
unmodified. A new edit after that never reuses an old revision. `SetValue` and `ReadFrom` start a
new document, which is unmodified.

`Revision` is that revision. Equal revisions mean the same text of the same document: a caller
that read the text before waiting on something (a server's answer) compares the revision it read
with `Revision()` to know whether the text has changed since.

`Buffer.Changes()` counts instead of naming: one more at every edit, undo, redo and `SetValue`, and
at a `CoreInitialText` in a buffer the editor was given. An undo gives back an old revision and
still raises the count, so the count orders the texts: a greater one is always the later. It is what
to hand a reader that must be told of texts in order, such as a language server.

## Buffers

A `Buffer` is an open document: its text, undo and redo, the marks, its revision and saved
revision, and what its highlighter made of each line. An `EditorCore` shows one buffer at a time.
Every core starts on an empty buffer of its own.

```go
notes := editor.NewBuffer(editor.BufferText(text), editor.BufferName("notes.md"))
core.SetBuffer(notes)   // show it; the buffer left keeps this editor's cursor as a place
back := core.Buffer()   // the buffer shown now
notes.Modified()        // per buffer, as Modified/MarkSaved/Revision on the core are for the shown one
```

- **A switch is not an edit.** `SetBuffer` sends no `ChangeEvent` and calls no `onChange`.
  - Input pending between keys settles, and Insert ends in Normal.
  - A `.` recording ends in its own buffer, so `.` repeats in the next.
  - The registers, the macro and `.` stay the editor's.
- **Each editor keeps a place in each buffer it has shown:** its cursor, its sticky column and its first shown line. Switching back restores them.
- **Edits follow everywhere.** An edit through any editor moves, by one rule, the marks, the jump list, the cursors of other editors showing the buffer, and the places in it.
  - A cursor on a removed line moves to the line that took its place.
  - Undo and redo move them too.
- **A buffer no widget shows** is edited through a headless core:
  - `NewEditorCore(CoreBuffer(b), CoreCommands(shown.Commands()))` runs the same commands, by the same code, as the shown editor;
  - `Detach` it when done.
- **`ReplaceFollowing(r, text)`** is `Replace` for an edit the user did not make, such as a reload from disk. It is one undo step, and the editor's own cursor and view stay with their text.
- **Revisions are a buffer's own;** two buffers may share a value.

## Find and replace

```go
r, ok := core.Find("term", core.Cursor(), editor.FindOptions{IgnoreCase: true, Wrap: true})
all := core.FindAll("term", editor.FindOptions{})
n, err := core.ReplaceAll("old", "new", editor.FindOptions{}) // one undo step
```

- A term matches whole grapheme clusters within one line.
- `FindOptions` has four flags: `IgnoreCase`, `Backward`, `Wrap` and `WholeWord`. The zero value
  is a literal, case-sensitive, forward search that stops at the end. `WholeWord` is Vim's `\<`
  and `\>`: where the term begins with a keyword character (`IsKeyword`) the match must start a
  word, and where it ends with one it must end a word. A word ends where the character class
  changes, so `漢字abc` holds the words `漢字` and `abc`.
- Searching forward, `Find` returns the first match that starts *after* `from`, so finding again
  from a match moves on. Searching backward, it returns the last match that starts before `from`.

The **active find** is what the editor shows and what `n` and `N` step through:

```go
core.SetFind("term", editor.FindOptions{IgnoreCase: true}) // mark it; n / N go through it
core.FindNext(false)                                       // as n; FindNext(true) is N
core.SetFind("", editor.FindOptions{})                     // clear it
```

- Each match on screen takes the `Alert` highlight style, laid over the host's own overlay
  (`SetHighlightOverlay`).
- An editor whose syntax styles leave `Alert` unset shows no marks. The cursor still goes to each
  match.
- With no active find, `n` and `N` are not consumed. An application can therefore keep an `n` of
  its own.
- In the Vim keyset, `*` and `#` find the whole word under the cursor (`g*` and `g#` without word
  boundaries) and make it the active find. A host that keeps a find of its own takes them
  instead: `SetFindHost(func(FindRequest) bool)` receives the word, the options, the direction and
  the count, and reports whether it took them.

**Replacing one match at a time** is a `ReplaceSession`. It walks the whole document from the
top, visiting each match once, so a replacement that contains the term is never visited again.
All the replacements of one session undo as a single step:

```go
s, ok := core.StartReplace("cat", "dog", editor.FindOptions{}) // the first match, selected
for ok {
	r, _ := s.Current()             // the match to ask about, selected in the editor
	more, err := s.Answer(ask(r))   // replace (true) or skip (false), then the next match
	if err != nil {
		return err
	}
	ok = more
}
// s.Stop() ends a session early; what was replaced stays
```

## The command line

The editor's `:` prompt runs **command lines**. So does `RunCommand`, for a host, a script or an
agent:

```go
err := core.RunCommand("42")          // go to line 42
err = core.RunCommand("replace a b")  // a verb and its arguments
```

| Line | Does |
|---|---|
| `<n>` | goes to line n, counted from 1, at its first non-blank character. `0` is line 1; past the last line it is refused, naming the line count. |
| `w`, `write` | saves (the host's `CoreOnWrite(false)`) |
| `wq` | saves, then quits once the write succeeded (`CoreOnWrite(true)`) |
| `x`, `exit` | saves if modified, then quits; quits at once if not |
| `q`, `quit` | quits (the host's `CoreOnQuit(false)`); the host decides what happens over unsaved work |
| `q!` | quits, discarding unsaved changes (`CoreOnQuit(true)`) |
| `find <term>` | makes the term the active find and goes to it. A term in lower case ignores case; one with a capital letter matches it exactly. |
| `replace <term> <with>` | the first word is the term and the rest of the line the replacement. With a widget to ask, it asks at each match; without one, it replaces every match. |
| `nohl` | clears the find's marks |

**Saving and quitting belong to the host.** The core asks for them through two hooks:

```go
editor.CoreOnWrite(func(quit bool) error { ... }) // w: false, wq / x: true
editor.CoreOnQuit(func(force bool) error { ... }) // q: false, q!: true
```

- `quit` asks the host to quit once *its* write has succeeded. A write may finish later, after a
  Save As dialog or a daemon round trip, so only the host knows when.
- Without a hook, `w` answers `ErrNoWriter` and `q` answers `ErrNoQuit`.
- Either editor takes them through `WithCore(CoreOnWrite(fn), CoreOnQuit(fn))`.

**Commands are a registry the host composes into.** Every core starts with `DefaultCommands()`:

```go
err := core.Commands().Add(editor.Command{
	Name:    "table",
	Aliases: []string{"tbl"},
	Args:    "<cols> <rows>",            // shown by Tab completion
	Help:    "insert a Markdown table",  // shown by Tab completion
	Run: func(x editor.CommandContext) error {
		// x.Core: the editor; x.Args: the words; x.Line: the rest of the line; x.Bang: "table!"
		return x.Core.Batch(func() error { ... })
	},
	// optional: what Tab offers for an argument; the prompt keeps those starting with x.Word
	Complete: func(x editor.CompleteContext) []string {
		// x.Args: the words before the one being completed; x.Word: that one, as typed so far
		return []string{"1", "2", "3"}
	},
})
```

- `Add` refuses a name or alias that is already registered (`ErrCommandExists`). To override one
  on purpose, use `Set`, which replaces it.
- `Remove`, `Lookup`, `All` and `Complete(prefix)` read and edit the registry.
- A name is letters, digits, `-` and `_`. It cannot be all digits, which would read as a line
  number.
- `CoreCommands(s)` gives a core a registry of its own. `CoreCommands(nil)` gives it none, and then
  `:` is not consumed.
- A command's error is shown in the prompt, which reopens with the line so it can be corrected.

## The prompt, `CommandLine`

`:` (in the Vim keyset, in Normal and Visual mode) opens a small dialog titled **VIM Commands**.
It opens over the editor, under the nearest `OverlayHost`:

- **Enter** runs the line. The prompt closes *first*, so a command can open a dialog of its own.
- **Esc** closes the prompt.
- **Tab** completes the verb:
  - with one candidate, Tab completes it, adds a space, and shows its arguments and help;
  - with several, it fills in their common prefix and lists every candidate, each as `name args —
    help`; further presses of Tab and Shift+Tab cycle through them;
  - once the line has a space, Tab completes the argument being typed from the command's
    `Complete`, in the same way: one candidate is filled in with a space, several are listed and
    cycled. A command without `Complete`, or with no candidate starting with the word, has Tab show
    its arguments and help instead.
- `replace` asks at each match on a small card in the corner, with the match selected behind it.
  **y** replaces, **n** skips, and **q** or **Esc** stops.

The title, the help line and the replace card's text are translated with the rest of the
toolkit's strings.

Both editors hold a prompt, on by default:

| Terminal `Editor` / GUI `Editor` | |
|---|---|
| `CommandLine()` | the prompt (`*CommandLine`) |
| `CommandLine().SetEnabled(false)` | no prompt: `:` reaches the application; `RunCommand` still works |
| `CommandLine().SetEnabled(on)`, `Enabled()` | turn it on or off at run time |
| `CommandLine().Open(initial)` | open it from a key or a menu row, with `initial` in the field |
| `CommandLine().IsOpen()` | whether it is showing |
| `Core().Commands()`, `Core().RunCommand(line)` | the core's |

Another editor widget can hold the same module: `NewCommandLine(owner, core)` and then
`SetEnabled(true)`. The owner is a `ContextOwner`, a widget with the `Context` it is mounted under
(every `Base`-embedding widget is one); the prompt opens only while it is mounted. A widget with a prompt of its own answers `:` through `SetCommandLine(open)`,
and calls `CommandLineClosed()` once its line has run or been cancelled: Insert's Ctrl-o waits for
that before Insert resumes.

### In QML

```qml
Editor {
    id: editor
    commandLine: true                         // the default
    onWriteRequested: App.save(quit)          // w, wq, x
    onQuitRequested: App.quit(force)          // q, q!
}
Shortcut { sequence: "Ctrl+P"; onActivated: editor.openCommandLine() }
```

The two signals are wired only when the document handles them. Without a handler, `w` answers in
the prompt that the editor cannot save.

## Registers

The Vim keyset keeps Vim's registers: the unnamed one, `a`–`z` (`A`–`Z` append), `0`–`9`, `-`,
and `+` and `*` (the system clipboard). Each holds characters, whole lines, or a block (a Visual
block's yank: its pieces, one per line, and its width in display cells, a wide character two and a
tab four).

| Function | Does |
|---|---|
| `Register()` / `SetRegister(text, linewise)` | the unnamed register |
| `NamedRegister(name)` / `SetNamedRegister(name, text, linewise)` | any register, as text (a block's pieces joined by `\n`) |
| `RegisterKind(name) (RegisterKind, bool)` | `RegisterChars`, `RegisterLines` or `RegisterBlock` |
| `NamedBlock(name) (pieces, width, ok)` / `SetNamedBlock(name, pieces, width)` | a block; width 0 is the widest piece's, and a smaller width is raised to it |

A block put (`p`, `P`) goes in on successive lines at the cursor's display column, padding short
lines with spaces, as Vim's does. Text read from the system clipboard is never a block.

## Modes

`Mode()` is `ModeNormal`, `ModeInsert`, `ModeVisual`, `ModeVisualLine`, `ModeVisualBlock`
(Ctrl-v) or `ModeReplace` (R). The three Visual modes share one set of bindings, and Replace
shares Insert's. `InsertOneShot()` reports Insert's Ctrl-o running its one Normal-mode command:
the mode is Normal until the command is complete. `OneShotMode()` says which mode it returns to,
`ModeInsert` or `ModeReplace`, so a status line can show `-- (insert) --` or `-- (replace) --`.

## Sentences and display rows

- `(` and `)` move by sentence, and `is` and `as` select sentences, by Vim's rules (a sentence ends
  at `.`, `!` or `?`, any closing `)`, `]`, `"` or `'`, then a blank or the line's end).
  **One difference from Vim:** a line of only blanks counts as empty, for sentences as for `{ }`,
  where Vim needs a line with nothing on it.
- `gj` and `gk` move by display row in wrapped text. A layout that wraps implements
  `EditorRowLayout`: `RowCount(line)`, `RowOf(line, col) (row, x)` and `ColAt(line, row, x)`, in
  its own units. The terminal `Editor`'s layout does. Without one, each line is one row.
- **Folds**: a layout that draws some runs of lines as one implements
  `EditorFoldLayout`: `FoldOf(line) (from, to, hidden, ok)`. The GUI's Rendered view does: a
  diagram's picture, or hidden metadata, while nothing is typed. As Vim's closed folds:
  - j, k, gj, gk, the arrows and the page moves count a fold as one row, and land on its first line
    at column 0;
  - a hidden fold is no row, and a move passes it;
  - an operator over a fold takes it whole, linewise (`x` and `D` too), and a linewise put goes below
    or above it.

  Without the interface, nothing folds.

## Writing aids

- **List editing** (`CoreListEditing`) continues, ends, nests and un-nests Markdown list items in
  Insert mode.
- **Table editing** (`CoreTableEditing`): in Insert mode, Tab on a table row goes to the next cell
  and selects its text, so typing replaces it.
  - Past a row's end it goes to the next row (passing over the `|---|` row).
  - Past the table's last cell it adds an empty row.
  - Shift+Tab goes back a cell.
  - With a cell selected, Backspace and Delete empty it.
- Both apply only on the lines `SetListEditingWhere` allows, so a Markdown host leaves its code
  blocks out.

## A worked example: a command a script or an agent could write

```go
// :upper — upper-case the selection, or the current line.
core.Commands().Add(editor.Command{
	Name: "upper", Help: "upper-case the selection or the line",
	Run: func(x editor.CommandContext) error {
		c := x.Core
		r, ok := c.Selection()
		if !ok {
			ln := c.Cursor().Line
			r = editor.TextRange{From: editor.TextPos{Line: ln}, To: editor.TextPos{Line: ln, Col: 1 << 30}}
		}
		_, err := c.Replace(r, strings.ToUpper(c.TextIn(r)))
		return err
	},
})
```

The function reads with `Selection` and `TextIn`, edits with `Replace`, and is one undo step.
The same seven functions (`Cursor`, `TextIn`, `Insert`, `Replace`, `Find`, `Batch` and
`RunCommand`) are what a scripting binding or an agent's tool needs to expose.

## Inside the core: who owns what

This section is for whoever changes the core. `EditorCore` holds one module per concern, each in
its own files. A module reaches another only through the contract named here, never by setting
its fields from outside.

| Concern | Owner (files, types) | What it offers the others |
|---|---|---|
| Input grammar | `editorcore_input.go` (`HandleKey`, `HandlePaste`, `insertStages`), `editorkeys.go` (`keyDispatch`: the mode and the input pending between keys), `editor_keytables.go` and `editor_commands.go` (the key declarations, as `keymap` commands), `editor_actions.go` (`Action`: its name, modes, whether it mutates, and what runs it), `editor_vimgrammar.go` and `editor_vimsubscopes.go` (Normal and Visual as Vim reads them), `keygrammar.go` (the count and g grammar, shared with `TableCore`), `editor_keymap.go` and `editor_keymap_compat.go` (`Keyset`, and the `Keymap`/`KeyChord` adapter) | A key becomes exactly one thing: an `Action` run through its table entry, typed text, or nothing (it bubbles). Insert's order is `insertStages`, and each stage's comment is its contract. A module that reacts to keys in Insert (Replace mode, the assists) is one of those stages; none reads keys on its own. |
| Text editing | `internal/text/buffer.go` (`text.Buffer`: the line primitives, the cursor, the sticky column), `editorcore_edit.go` (the public functions: `Insert`, `Delete`, `Replace`, `Batch`), and the Vim edits over them (`editor_vimoperators.go`, `editor_vimedits.go`, `editor_vimvisual.go`, `editor_vimblock.go`, `editor_vimreplace.go`, `editor_viminsert.go`) with their motions and objects (`editor_motions.go`, `editor_vimmotions.go`, `editor_vimobjects.go`, `editor_vimsentences.go`, `editor_vimrows.go`) | Every change to the lines goes through a `text.Buffer` primitive. Every edit ends in `edited`, which gives the text a new revision, tells the layout which lines changed (`EditorLayout.Changed`), reveals the cursor and publishes `ChangeEvent` when it has a subscriber. A `Batch` holds that until its outermost call returns. |
| History | `edithistory.go` (the undo groups), `editor_history.go` (`snapshot`, `beginGroup`, undo and redo, `edited`), `editor_vimrepeat.go` (`.`), `editor_vimmacros.go` (macros), `editor_jumps.go` and `jumplist.go` (Ctrl+O and Ctrl+I), `editregister.go` and `editor_clipboard.go` (the registers and the system clipboard) | An edit opens its group with `beginGroup` before it changes anything: a Normal-mode edit is one group, an Insert session one. A group keeps the cursor, marks and revision before it; the line primitives (`textbuffer.go`) hand it what takes each change back (`undoOp`), so no group copies the text. Undo and redo replay a group over the lines it reaches, move the marks, the other editors on the buffer and the places left in it, then notify like an edit. `.` and macros replay what they recorded through the input path (`HandleKey`, typed text, `HandlePaste`), so they need nothing from the edits. |
| Search | `editorcore_find.go` (`FindOptions`, the active find, `ReplaceSession`), `editor_vimstar.go` (`*` and `#`, and `FindRequest` for a host that keeps its own find) | Matching is over buffer positions and whole grapheme clusters. Replacement edits through `Replace`, a core function, and a `ReplaceSession`'s replacements join one undo group. |
| Completion | `commandline_complete.go`, on the `CommandLine` widget, not the core | The core offers only the registry: `Commands`, and each `Command`'s `Complete(CompleteContext)`. The prompt does the walking and the dropdown. The core completes nothing in the text itself. |
| Command line | `editorcore_commands.go` (`Command`, `Commands`, `RunCommand`) | A verb runs with a `CommandContext` carrying the `*EditorCore`, and edits through the public functions like any host. Its refusals are sentinels the prompt words itself (`promptSays`). |
| Assists | `editor_tables.go` (Tab walks a Markdown table's cells), `editor_lists.go` (Markdown list items), `editor_indent.go` (auto-indent and the indent unit) | The table and list assists are one Insert stage (`assistStage`, the table first). Each is offered a key and its command, and edits as any edit does: `beginGroup` (in Insert, the session's open group), `textBuffer`, then `edited`. Off their lines, they settle nothing. |
| Presentation state | `editor_highlight.go` (`highlightCache`), `editor_indentmarks.go`, `editor_vimfolds.go` (what a layout draws as one row) | The core keeps no cells. It reaches its widget through `EditorLayout` and the optional `EditorViewport`, `EditorRowLayout` and `EditorFoldLayout`, in the widget's own units. |

### Splits that were not made

- **TextArea does not run on `EditorCore`.** TextArea stays a widget of its own, and so no
  shared "edit actions" interface is drawn between the two: nothing but TextArea would
  implement it.
- **No narrower host interface for the command registry.** `Command.Run` and `Complete` take
  contexts carrying `*EditorCore`. A host that is not an editor would need the registry
  redesigned, not an interface extracted.
- **A motion and an operator's target stay separate functions.** They differ by Vim's own
  definitions, not by drift: an operator's `j` is linewise over fold rows where the motion keeps
  the sticky column, `d$` is inclusive, and an operator's `l` reaches the line's length. The
  positions they use already come from shared helpers (the paragraph, sentence, word and find
  walks).
