// Package lsp is a client for language servers: programs that know a programming language, and answer an editor's
// questions about the files that it has open.
//
// A Server is one such program for one folder. It is started by the caller's Launch, told of each open file (Doc), and
// started again when it ends unasked. A caller hands over whole texts with its own count of changes; what changed is
// worked out here, as the message is written. Ask is a question about a file's text at one count of changes: the
// server answers it for that text, neither an older nor a later one.
//
// # Concurrency Model
//
//   - Every method may be called from any goroutine.
//   - Start, Restart, Can, State, FilesChanged, SettingsChanged, Open and a Doc's methods never wait for the server:
//     a UI loop may call them.
//   - Ask, AskServer and Close wait. They are called off a UI loop.
//   - The functions of Events, and Config.Settings, are called one at a time, in the order in which the server spoke,
//     on a goroutine of the Server's. They must not wait, nor call Close. After Close has returned none is called.
package lsp
