package engine

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// Projects are ChatGPT "gizmos" of type snorlax, with ids g-p-... (measured
// live 2026-10-12, see docs/projects-library.md).

// Project is a project as the sidebar and its page show it.
type Project struct {
	ID, Name     string
	Description  string
	Instructions string
	Emoji, Theme string
	// ProjectOnlyMemory is true when the project keeps its own memory and
	// hides it from outside chats ("project-only"); false shares memory.
	ProjectOnlyMemory bool
	Created, Updated  time.Time
	LastUsed          time.Time
	Archived          bool
	CanDelete         bool
}

// ProjectDetail is a project with its sources.
type ProjectDetail struct {
	Project
	Sources []ProjectFile
}

// ProjectFile is one source file of a project.
type ProjectFile struct {
	ID, Name, Type string
	Size           int64
	Created        time.Time
}

// ProjectUpdate lists what to change; nil leaves a field as it is.
type ProjectUpdate struct {
	Name, Instructions *string
	ProjectOnlyMemory  *bool
}

type gizmoJSON struct {
	ID           string `json:"id"`
	Instructions string `json:"instructions"`
	Display      struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		Emoji       string `json:"emoji"`
		Theme       string `json:"theme"`
	} `json:"display"`
	CreatedAt     string `json:"created_at"`
	UpdatedAt     string `json:"updated_at"`
	LastInteract  string `json:"last_interacted_at"`
	MemoryScope   string `json:"memory_scope"`
	IsArchived    bool   `json:"is_archived"`
	CurrentUserPm struct {
		CanDelete bool `json:"can_delete"`
	} `json:"current_user_permission"`
}

func parseISO(s string) time.Time {
	t, _ := time.Parse(time.RFC3339Nano, s)
	return t
}

func (g gizmoJSON) project() Project {
	return Project{
		ID: g.ID, Name: g.Display.Name, Description: g.Display.Description,
		Instructions: g.Instructions, Emoji: g.Display.Emoji, Theme: g.Display.Theme,
		ProjectOnlyMemory: strings.HasPrefix(g.MemoryScope, "project"),
		Created:           parseISO(g.CreatedAt), Updated: parseISO(g.UpdatedAt), LastUsed: parseISO(g.LastInteract),
		Archived: g.IsArchived, CanDelete: g.CurrentUserPm.CanDelete,
	}
}

// findGizmo digs the gizmo out of the shapes ChatGPT wraps it in:
// {"gizmo":{...}}, {"resource":{"gizmo":{...}}} or the object itself.
func findGizmo(raw json.RawMessage) (gizmoJSON, bool) {
	var probe map[string]json.RawMessage
	if json.Unmarshal(raw, &probe) != nil {
		return gizmoJSON{}, false
	}
	for _, k := range []string{"resource", "gizmo"} {
		if inner, ok := probe[k]; ok {
			if g, ok := findGizmo(inner); ok {
				return g, true
			}
		}
	}
	var g gizmoJSON
	if json.Unmarshal(raw, &g) == nil && strings.HasPrefix(g.ID, "g-p-") {
		return g, true
	}
	return gizmoJSON{}, false
}

// parseProjectList reads the sidebar: {items:[...],cursor}.
func parseProjectList(body string) ([]Project, string, error) {
	var r struct {
		Items  []json.RawMessage `json:"items"`
		Cursor *string           `json:"cursor"`
	}
	if err := json.Unmarshal([]byte(body), &r); err != nil {
		return nil, "", errors.New("could not read the project list")
	}
	var out []Project
	for _, it := range r.Items {
		if g, ok := findGizmo(it); ok {
			out = append(out, g.project())
		}
	}
	cursor := ""
	if r.Cursor != nil {
		cursor = *r.Cursor
	}
	return out, cursor, nil
}

func parseProjectDetail(body string) (ProjectDetail, error) {
	var r struct {
		Files []struct {
			FileID    string `json:"file_id"`
			ID        string `json:"id"`
			Name      string `json:"name"`
			FileName  string `json:"file_name"`
			Type      string `json:"type"`
			MimeType  string `json:"mime_type"`
			Size      int64  `json:"size"`
			SizeBytes int64  `json:"size_bytes"`
			CreatedAt string `json:"created_at"`
		} `json:"files"`
	}
	g, ok := findGizmo(json.RawMessage(body))
	if !ok {
		return ProjectDetail{}, errors.New("could not read the project")
	}
	_ = json.Unmarshal([]byte(body), &r)
	d := ProjectDetail{Project: g.project()}
	for _, f := range r.Files {
		id := f.FileID
		if id == "" {
			id = f.ID
		}
		d.Sources = append(d.Sources, ProjectFile{
			ID: id, Name: firstNonEmpty(f.Name, f.FileName), Type: firstNonEmpty(f.Type, f.MimeType),
			Size: max(f.Size, f.SizeBytes), Created: parseISO(f.CreatedAt),
		})
	}
	return d, nil
}

// CheckProjectID refuses an id that cannot be a project id.
func CheckProjectID(id string) error {
	if !strings.HasPrefix(id, "g-p-") || !validID(id) {
		return fmt.Errorf("%q is not a ChatGPT project id (they start with g-p-)", id)
	}
	return nil
}

// Projects lists the account's projects, newest activity first as the
// sidebar gives them.
func (e *Engine) Projects() ([]Project, error) {
	var all []Project
	cursor := ""
	for page := 0; page < 20; page++ {
		path := "/backend-api/gizmos/snorlax/sidebar?conversations_per_gizmo=0&limit=50&owned_only=false"
		if cursor != "" {
			path += "&cursor=" + url.QueryEscape(cursor)
		}
		body, err := e.call("request", 30*time.Second, "GET", path, nil)
		if err != nil {
			return nil, err
		}
		items, next, err := parseProjectList(body)
		if err != nil {
			return nil, err
		}
		all = append(all, items...)
		if next == "" || len(items) == 0 {
			break
		}
		cursor = next
	}
	return all, nil
}

// Project reads one project with its sources.
func (e *Engine) Project(id string) (ProjectDetail, error) {
	if err := CheckProjectID(id); err != nil {
		return ProjectDetail{}, err
	}
	body, err := e.call("request", 30*time.Second, "GET", "/backend-api/gizmos/"+url.PathEscape(id)+"?include_file_limits=true", nil)
	if err != nil {
		return ProjectDetail{}, err
	}
	return parseProjectDetail(body)
}

// memoryScope is the value the app sends: "project_v2" keeps the project's
// memory to itself, "global" shares it with outside chats; a new project
// starts as "unset" (measured live 2026-10-12).
func memoryScope(projectOnly bool, creating bool) string {
	switch {
	case projectOnly:
		return "project_v2"
	case creating:
		return "unset"
	}
	return "global"
}

// CreateProject makes a project. Instructions may be empty.
func (e *Engine) CreateProject(name, instructions string, projectOnlyMemory bool) (Project, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return Project{}, errors.New("a project needs a name")
	}
	req, _ := json.Marshal(map[string]any{
		"name": name, "instructions": instructions, "emoji": nil, "theme": nil,
		"memory_scope": memoryScope(projectOnlyMemory, true),
	})
	body, err := e.call("request", 30*time.Second, "POST", "/backend-api/projects", string(req))
	if err != nil {
		return Project{}, err
	}
	g, ok := findGizmo(json.RawMessage(body))
	if !ok {
		return Project{}, errors.New("ChatGPT did not return the new project")
	}
	return g.project(), nil
}

// UpdateProject changes the name, the instructions or the memory scope.
// The request carries every field, so the others are read first.
func (e *Engine) UpdateProject(id string, u ProjectUpdate) (Project, error) {
	cur, err := e.Project(id)
	if err != nil {
		return Project{}, err
	}
	name, instr, only := cur.Name, cur.Instructions, cur.ProjectOnlyMemory
	if u.Name != nil {
		if strings.TrimSpace(*u.Name) == "" {
			return Project{}, errors.New("a project needs a name")
		}
		name = strings.TrimSpace(*u.Name)
	}
	if u.Instructions != nil {
		instr = *u.Instructions
	}
	if u.ProjectOnlyMemory != nil {
		only = *u.ProjectOnlyMemory
	}
	fields := map[string]any{"name": name, "instructions": instr, "emoji": nilIfEmpty(cur.Emoji), "theme": nilIfEmpty(cur.Theme)}
	if only != cur.ProjectOnlyMemory {
		fields["memory_scope"] = memoryScope(only, false)
	}
	req, _ := json.Marshal(fields)
	body, err := e.call("request", 30*time.Second, "PATCH", "/backend-api/projects/"+url.PathEscape(id), string(req))
	if err != nil {
		return Project{}, err
	}
	g, ok := findGizmo(json.RawMessage(body))
	if !ok {
		return Project{}, errors.New("ChatGPT did not return the changed project")
	}
	return g.project(), nil
}

func nilIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// DeleteProject deletes a project for good, with all its chats and tasks
// (files saved to the Library stay).
func (e *Engine) DeleteProject(id string) error {
	if err := CheckProjectID(id); err != nil {
		return err
	}
	_, err := e.call("request", 30*time.Second, "DELETE", "/backend-api/gizmos/"+url.PathEscape(id), nil)
	return err
}

// ProjectChats lists the chats of a project, one page; cursor "" starts.
// The returned cursor is "" at the end.
func (e *Engine) ProjectChats(id, cursor string) ([]Conversation, string, error) {
	if err := CheckProjectID(id); err != nil {
		return nil, "", err
	}
	path := "/backend-api/gizmos/" + url.PathEscape(id) + "/conversations?limit=50&owned_only=false"
	if cursor != "" {
		path += "&cursor=" + url.QueryEscape(cursor)
	}
	body, err := e.call("request", 30*time.Second, "GET", path, nil)
	if err != nil {
		return nil, "", err
	}
	items, err := parseConversations(body)
	if err != nil {
		return nil, "", err
	}
	var next struct{ Cursor *string }
	_ = json.Unmarshal([]byte(body), &next)
	if next.Cursor != nil {
		cursor = *next.Cursor
	} else {
		cursor = ""
	}
	return items, cursor, nil
}

// RemoveProjectSource takes a file out of a project's sources.
func (e *Engine) RemoveProjectSource(projectID, fileID string) error {
	if err := CheckProjectID(projectID); err != nil {
		return err
	}
	if !fileIDRE.MatchString(fileID) {
		return errors.New("not a ChatGPT file id")
	}
	_, err := e.call("request", 30*time.Second, "DELETE", "/backend-api/projects/"+url.PathEscape(projectID)+"/files/"+url.PathEscape(fileID), nil)
	return err
}
