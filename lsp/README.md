# lsp — a client for language servers

A language server knows a programming language, and answers an editor's questions about the files that are open in it
(the [Language Server Protocol](https://microsoft.github.io/language-server-protocol/)). This package starts one for a
folder, keeps it running, tells it of the files, and asks it. It knows no widget, and no server in particular.

```go
s := lsp.Start(lsp.Config{
	Name:   "gopls",
	Root:   "/home/me/project",
	Launch: startGopls, // func(ctx) (lsp.Process, error): yours, as what a process tree is differs by system
	Events: lsp.Events{Diagnostics: func(path string, version uint64, list []lsp.Diagnostic) { … }},
})
defer s.Close(ctx)

d, err := s.Open("/home/me/project/main.go", "go", text, version) // version: your own count of changes
d.Change(newText, newVersion)                                     // never waits

where := lsp.Point{Line: 3, Byte: 7}
locations, err := lsp.Ask[[]lsp.Location](ctx, d, version, "textDocument/definition", map[string]any{
	"textDocument": map[string]string{"uri": lsp.PathURI(d.Path())},
	"position":     d.Position(text, where),
})
```

| | |
|---|---|
| **Whole texts in, changes out** | `Change` takes the file's text. The one range that differs is worked out as the message is written: of several changes that wait for a slow server it gets the last |
| **A question is about one text** | `Ask` names the count of changes its places are for. The server has that text as it reads the question, neither an older nor a later one; a question for a text that is another by now is `ErrOutdated` |
| **Places** | a `Point` is a line and the bytes before it. `Doc.Position` and `Doc.Point` go between it and the server's own counting, UTF-8 where it can and else UTF-16 |
| **A crash** | the caller is told, and the server started again with the open files: after 1 s, then twice as long each time up to 30 s. Five ends without three good minutes between them are `Failed`, with the last of its stderr; `Restart` leads out |
| **What never waits** | everything but `Ask`, `AskServer` and `Close`, which are called off a UI loop |
| **What is heard** | the functions of `Events`, and `Config.Settings`, one at a time and in order, on a goroutine of the server's |

- **Text:** a lone CR is sent as a space, and a byte that is no UTF-8 as a question mark: the same length, so every
  place stays the same place. A text of more than 16 MiB goes without (`ErrTooLarge`).
- **What a server can do:** `Server.Can("textDocument/hover", d)`, from its hello and from what it registers later.
- **Files that change on the disk:** `Server.FilesChanged`; the patterns it wants to hear of are `Events.Watch`.
- **Edits that the server asks for** (`workspace/applyEdit`) are refused for now.

[`lsp/jsonrpc`](jsonrpc/link.go) is the protocol underneath: JSON-RPC 2.0 with `Content-Length` headers, both sides
asking. [`lsp/lsptest`](lsptest/lsptest.go) is a server to test with, in Go, over pipes; it applies the changes that it
is sent, and runs in `testing/synctest`.
