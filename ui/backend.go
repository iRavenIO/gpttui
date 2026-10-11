// Package ui is gpttui's window: conversations on the left, the chat on the
// right, a composer under it, a status line, a ":" command line and a "?"
// help, as in the owner's other tools. It talks to ChatGPT only through a
// Backend, so it builds and tests on its own.
package ui

import "time"

// Conversation is one entry of the sidebar.
type Conversation struct {
	ID, Title        string
	Updated          time.Time
	Pinned, Archived bool
}

// Message is one turn of a thread. Role is "user" or "assistant".
type Message struct {
	ID, Role, Text string
	Created        time.Time
}

// Thread is an open conversation.
type Thread struct {
	ID, Title string
	Model     string // the conversation's default model, when known
	Messages  []Message
}

// Model is a ChatGPT model the account can use.
type Model struct {
	Slug, Title, Description string
}

// Event is what Send streams back. Text is the whole answer so far.
type Event struct {
	Kind                      string // "start" | "delta" | "done" | "error"
	ConversationID, MessageID string
	Text                      string
	Err                       error
}

// Backend is what the window needs from the engine.
type Backend interface {
	// Conversations returns one page; a full page means there may be more.
	Conversations(offset, limit int) ([]Conversation, error)
	Open(id string) (Thread, error)
	New(temporary bool) error
	Send(text string) (<-chan Event, error)
	Stop() error
	Models() ([]Model, error)
	Speak(conversationID, messageID, voice string) ([]byte, error)
	// SignedIn says whether the account is signed in; when it is not, err
	// says what to do.
	SignedIn() (bool, string, error)
}

// ModelSetter is optional: a Backend that can choose the model for the
// new chats it opens implements it, and ":model SLUG" uses it.
type ModelSetter interface {
	SetModel(slug string) error
}

// Options are the window's settings.
type Options struct {
	ReadAloud   string          // "chatgpt" (default) or "susu"
	Voice       string          // ChatGPT's read aloud voice ("" means the account's)
	Model       string          // the model shown in the status line at start
	HistoryPath string          // the ":" line's history ("" keeps none)
	Quit        <-chan struct{} // closing it closes the window (a closed terminal)
}
