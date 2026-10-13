// Package ui is gpttui's window: conversations on the left, the chat on the
// right, a composer under it, a status line, a ":" command line and a "?"
// help, as in the owner's other tools. It talks to ChatGPT only through a
// Backend, so it builds and tests on its own.
package ui

import (
	"errors"
	"time"
)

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
	Attachments    []Attachment // files sent with a user message
	Images         []Image      // pictures shown with the message (charts)
}

// Attachment is a file on a user message.
type Attachment struct {
	Name, Mime string
	Size       int64
}

// Image is a picture ChatGPT showed: a chart, a made image or an upload.
type Image struct {
	FileID string
	W, H   int
}

// Thread is an open conversation.
type Thread struct {
	ID, Title string
	Model     string // the conversation's default model, when known
	Messages  []Message
	Sources   map[string]Source // pages the answers cite, by ref ("turn3search1")
}

// Source is a page an answer cites.
type Source struct {
	URL, Title, Domain, Snippet string
}

// Sourcer is optional: a Backend that can read a conversation's sources
// implements it, and the window asks once an answer is complete (the
// stream brings the citation tags before the pages they point to).
type Sourcer interface {
	Sources(conversationID string) (map[string]Source, error)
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
	Title                     string  // the new chat's title, on "done" when the stream named it
	Images                    []Image // every image of this answer so far
	Err                       error
}

// Backend is what the window needs from the engine.
type Backend interface {
	// Conversations returns one page; a full page means there may be more.
	Conversations(offset, limit int) ([]Conversation, error)
	Open(id string) (Thread, error)
	// Title fetches that one conversation (never the list) for its title.
	Title(id string) (string, error)
	New(temporary bool) error
	// Send sends text with the local files attached (text may be empty
	// when there are files).
	Send(text string, files []string) (<-chan Event, error)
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
	ControlPath string          // the socket other programs control reading aloud on; "" none
	Voice       string          // ChatGPT's read aloud voice ("" means the account's)
	Model       string          // the model shown in the status line at start
	HistoryPath string          // the ":" line's history ("" keeps none)
	CachePath   string          // the list saved on disk ("" keeps none)
	PinPath     string          // the chats pinned in gpttui, saved on disk ("" keeps none)
	PasteAsFile int             // a paste longer than this many characters becomes a file (0: never)
	PasteDir    string          // where pasted files are written ("" uses the system's temporary folder)
	Images      string          // "off" draws no pictures and fetches none; else on
	Previews    string          // "off" shows no link previews and no pictures from the web; else on
	ImageDir    string          // where fetched pictures are kept (<id>.png)
	Quit        <-chan struct{} // closing it closes the window (a closed terminal)
	// Log records what happens (normal-mode keys, the status line), never
	// typed text; nil logs nothing.
	Log func(format string, args ...any)
}

// Sharer is optional: a Backend that can make ChatGPT's public share link
// of a conversation implements it ("S", ":share", ":unshare").
type Sharer interface {
	Share(conversationID string) (url, shareID string, err error)
	Unshare(shareID string) error
}

// Tooler is optional: a Backend that can use one of the page's tools for
// the next message (web search, deep research, ...) implements it; "" is
// none (":tool", "+").
type Tooler interface {
	SetTool(name string) error
}

// Manager is optional: a Backend that can rename and delete conversations
// in the account implements it (":rename", ":delete").
type Manager interface {
	Rename(conversationID, title string) error
	Delete(conversationID string) error
}

// Imager is optional: a Backend that can fetch the pictures ChatGPT
// showed implements it; without it images stand as a line of text.
type Imager interface {
	Image(fileID string) ([]byte, error)
}

// WebImagePrefix starts the id of a picture that lives on the web: the
// rest is its address, and the Imager fetches it from there.
const WebImagePrefix = "url:"

// WebPreview is what a link shows. Image is an address, or empty.
type WebPreview struct {
	Site, Title, Desc, Image string
	IsImage                  bool // the link is a picture itself
}

// Previewer is optional: a Backend that can read the page a link points to
// implements it, and answers show a card under them.
type Previewer interface {
	Preview(addr string) (WebPreview, error)
}

// Dictator is optional: a Backend that can turn speech into text for the
// composer implements it ("d", ctrl+d in the composer).
type Dictator interface {
	DictateStart() error
	DictateStop() (string, error)
}

// Voicer is optional: a Backend that can hold a live voice conversation
// on the open chat implements it ("v", ":talk").
type Voicer interface {
	VoiceStart() (<-chan VoiceEvent, error)
	VoiceMute(muted bool) error
	VoiceEnd() error
}

// VoiceEvent is what voice mode reports. Turns is the whole transcript so
// far; nil means it did not change.
type VoiceEvent struct {
	State          string // "connecting" | "listening" | "muted" | "ended" | "error"
	Turns          []VoiceTurn
	ConversationID string
	Err            error
}

// VoiceTurn is one turn of the transcript. Role is "user" or "assistant".
type VoiceTurn struct{ Role, Text string }

// Errors a Backend gives that the window acts on (the adapter translates
// the engine's to these).
var (
	// ErrBusy: the page is held by another request.
	ErrBusy = errors.New("ChatGPT is still answering: wait for it, or stop it")
	// ErrRateLimited: ChatGPT answered HTTP 429.
	ErrRateLimited = errors.New("ChatGPT is limiting requests: wait a minute and try again")
	// ErrPageChanged: the page was loading another address meanwhile.
	ErrPageChanged = errors.New("the ChatGPT page was changing; try again")
	// ErrVoiceCancelled: VoiceEnd came before voice mode had started.
	ErrVoiceCancelled = errors.New("voice mode was cancelled")
)

// --- Projects and the Library (see docs/projects-library.md) ---------------------

// Project is a ChatGPT project.
type Project struct {
	ID, Name, Description, Instructions string
	Emoji, Theme                        string
	ProjectOnlyMemory                   bool // its memory is hidden from outside chats
	Created, Updated, LastUsed          time.Time
	Archived, CanDelete                 bool
}

// ProjectFile is one source of a project.
type ProjectFile struct {
	ID, Name, Type string
	Size           int64
	Created        time.Time
}

// ProjectDetail is a project with its sources.
type ProjectDetail struct {
	Project
	Sources []ProjectFile
}

// ProjectEdit lists what UpdateProject changes; nil leaves a field.
type ProjectEdit struct {
	Name, Instructions *string
	ProjectOnlyMemory  *bool
}

// Projector is optional: a Backend that has projects implements it, and the
// Projects section appears.
type Projector interface {
	Projects() ([]Project, error)
	Project(id string) (ProjectDetail, error)
	CreateProject(name, instructions string, projectOnlyMemory bool) (Project, error)
	UpdateProject(id string, edit ProjectEdit) (Project, error)
	// DeleteProject deletes the project with all its chats, for good.
	DeleteProject(id string) error
	// ProjectChats is one page of the project's chats; cursor "" starts and
	// the returned cursor is "" at the end.
	ProjectChats(id, cursor string) ([]Conversation, string, error)
	AddProjectFile(id, path string) error
	AddProjectText(id, title, text string) error
	RemoveProjectSource(id, fileID string) error
	// NewInProject shows the project's page: the next Send starts a chat
	// in the project (a project chat cannot be temporary).
	NewInProject(id string) error
}

// LibraryItem is a file or a folder of the Library.
type LibraryItem struct {
	ID, Kind, FileID, Name, ParentID, MIME, Ext, Category string // Kind is "file" or "folder"
	Size                                                  int64
	Updated, Created                                      time.Time
	ChatID                                                string // the chat the file came from
	Favorite                                              bool
	FavoriteID                                            string
	Trashed                                               bool
}

// IsFolder says whether the item is a folder.
func (i LibraryItem) IsFolder() bool { return i.Kind == "folder" }

// LibraryQuery says what to list: Search wins over Favorites, Trash, the
// filters and the folder.
type LibraryQuery struct {
	Folder    string // a directory id; "" is the top
	Search    string
	Favorites bool
	Trash     bool
	Category  string // "", image, document, spreadsheet, presentation, pdf
	Source    string // "", uploaded, generated
	Cursor    string
}

// LibraryUsage is the storage used.
type LibraryUsage struct {
	Plan                  string
	UsedBytes, LimitBytes int64
	ByType                map[string]LibraryTypeUsage
	Uploaded, Generated   int64
}

// LibraryTypeUsage is the size and number of the files of one type.
type LibraryTypeUsage struct {
	Bytes int64
	Count int
}

// Librarian is optional: a Backend that has the Library implements it, and
// the Library section appears.
type Librarian interface {
	// Library is one page; the returned cursor is "" at the end.
	Library(q LibraryQuery) ([]LibraryItem, string, error)
	LibraryFolders(parent string) ([]LibraryItem, error)
	LibraryUsage() (LibraryUsage, error)
	CreateLibraryFolder(name, parent string) (LibraryItem, error)
	RenameLibraryFile(id, name string) error
	MoveLibraryFile(id, folder string) error
	DeleteLibraryFolder(id string) error // for good, with everything in it
	FavoriteLibraryFile(id string) (favoriteID string, err error)
	UnfavoriteLibraryFile(favoriteID string) error
	// TrashLibraryFiles moves files to the Trash, kept 30 days.
	TrashLibraryFiles(items []LibraryItem) error
	RestoreLibraryFile(id string) error
	DeleteLibraryFileForever(item LibraryItem) error
	UploadToLibrary(path string) error
	DownloadLibraryFile(fileID string) ([]byte, error)
}
