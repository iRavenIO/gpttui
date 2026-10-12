package ui

import (
	"fmt"
	"strconv"
	"time"
)

// projFake is a Backend with projects: it keeps them in memory and records
// the calls it gets.
type projFake struct {
	*fakeBackend
	projects []Project
	sources  map[string][]ProjectFile
	chats    map[string][]Conversation
	pageSize int
	err      error // returned by the change calls
	nextID   int
}

func newProjFake() *projFake {
	t := time.Now().Add(-48 * time.Hour)
	return &projFake{
		fakeBackend: &fakeBackend{},
		projects: []Project{
			{ID: "g-p-1", Name: "Alpha", Instructions: "Be brief.\nAnswer in English.", Updated: t, Created: t, CanDelete: true},
			{ID: "g-p-2", Name: "Beta notes", Updated: t, Emoji: "📚", ProjectOnlyMemory: true, CanDelete: true},
			{ID: "g-p-3", Name: "Gamma", Updated: t, CanDelete: true},
		},
		sources: map[string][]ProjectFile{
			"g-p-1": {{ID: "file-1", Name: "spec.pdf", Type: "application/pdf", Size: 2048, Created: t}, {ID: "file-2", Name: "notes.txt", Type: "text/plain", Size: 12, Created: t}},
		},
		chats:    map[string][]Conversation{},
		pageSize: 2,
	}
}

func (f *projFake) Projects() ([]Project, error) {
	f.log("projects")
	return append([]Project{}, f.projects...), nil
}

func (f *projFake) Project(id string) (ProjectDetail, error) {
	f.log("project " + id)
	for _, p := range f.projects {
		if p.ID == id {
			return ProjectDetail{Project: p, Sources: append([]ProjectFile{}, f.sources[id]...)}, nil
		}
	}
	return ProjectDetail{}, fmt.Errorf("no such project")
}

func (f *projFake) CreateProject(name, instructions string, only bool) (Project, error) {
	f.log("create " + name)
	if f.err != nil {
		return Project{}, f.err
	}
	f.nextID++
	p := Project{ID: "g-p-new" + strconv.Itoa(f.nextID), Name: name, Instructions: instructions, ProjectOnlyMemory: only, Updated: time.Now(), CanDelete: true}
	f.projects = append([]Project{p}, f.projects...)
	return p, nil
}

func (f *projFake) UpdateProject(id string, e ProjectEdit) (Project, error) {
	line := "update " + id
	if e.Name != nil {
		line += " name=" + *e.Name
	}
	if e.Instructions != nil {
		line += " instructions=" + *e.Instructions
	}
	if e.ProjectOnlyMemory != nil {
		line += " only=" + strconv.FormatBool(*e.ProjectOnlyMemory)
	}
	f.log(line)
	if f.err != nil {
		return Project{}, f.err
	}
	for i := range f.projects {
		if f.projects[i].ID == id {
			applyProjectEdit(&f.projects[i], e, Project{})
			return f.projects[i], nil
		}
	}
	return Project{}, fmt.Errorf("no such project")
}

func (f *projFake) DeleteProject(id string) error {
	f.log("delete " + id)
	if f.err != nil {
		return f.err
	}
	for i, p := range f.projects {
		if p.ID == id {
			f.projects = append(f.projects[:i:i], f.projects[i+1:]...)
			break
		}
	}
	return nil
}

func (f *projFake) ProjectChats(id, cursor string) ([]Conversation, string, error) {
	f.log("chats " + id + " " + cursor)
	all := f.chats[id]
	from, _ := strconv.Atoi(cursor)
	to := min(len(all), from+f.pageSize)
	next := ""
	if to < len(all) {
		next = strconv.Itoa(to)
	}
	return append([]Conversation{}, all[from:to]...), next, nil
}

func (f *projFake) AddProjectFile(id, path string) error {
	f.log("addfile " + id + " " + path)
	return f.err
}

func (f *projFake) AddProjectText(id, title, text string) error {
	f.log("addtext " + id + " " + title + " " + text)
	return f.err
}

func (f *projFake) RemoveProjectSource(id, fileID string) error {
	f.log("rmsource " + id + " " + fileID)
	if f.err != nil {
		return f.err
	}
	var keep []ProjectFile
	for _, s := range f.sources[id] {
		if s.ID != fileID {
			keep = append(keep, s)
		}
	}
	f.sources[id] = keep
	return nil
}

func (f *projFake) NewInProject(id string) error {
	f.log("newinproject " + id)
	return nil
}
