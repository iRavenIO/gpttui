package main

import (
	"gitlab.com/koushamad/gpttui/engine"
	"gitlab.com/koushamad/gpttui/ui"
)

// The window's Projects and Library (ui.Projector and ui.Librarian).

func uiProject(p engine.Project) ui.Project {
	return ui.Project{
		ID: p.ID, Name: p.Name, Description: p.Description, Instructions: p.Instructions,
		Emoji: p.Emoji, Theme: p.Theme, ProjectOnlyMemory: p.ProjectOnlyMemory,
		Created: p.Created, Updated: p.Updated, LastUsed: p.LastUsed, Archived: p.Archived, CanDelete: p.CanDelete,
	}
}

func uiProjectFiles(in []engine.ProjectFile) []ui.ProjectFile {
	out := make([]ui.ProjectFile, len(in))
	for i, f := range in {
		out[i] = ui.ProjectFile(f)
	}
	return out
}

func (b backend) Projects() ([]ui.Project, error) {
	ps, err := b.e.Projects()
	out := make([]ui.Project, len(ps))
	for i, p := range ps {
		out[i] = uiProject(p)
	}
	return out, uiErr(err)
}

func (b backend) Project(id string) (ui.ProjectDetail, error) {
	d, err := b.e.Project(id)
	return ui.ProjectDetail{Project: uiProject(d.Project), Sources: uiProjectFiles(d.Sources)}, uiErr(err)
}

func (b backend) CreateProject(name, instructions string, projectOnlyMemory bool) (ui.Project, error) {
	p, err := b.e.CreateProject(name, instructions, projectOnlyMemory)
	return uiProject(p), uiErr(err)
}

func (b backend) UpdateProject(id string, edit ui.ProjectEdit) (ui.Project, error) {
	p, err := b.e.UpdateProject(id, engine.ProjectUpdate{Name: edit.Name, Instructions: edit.Instructions, ProjectOnlyMemory: edit.ProjectOnlyMemory})
	return uiProject(p), uiErr(err)
}

func (b backend) DeleteProject(id string) error { return uiErr(b.e.DeleteProject(id)) }

func (b backend) ProjectChats(id, cursor string) ([]ui.Conversation, string, error) {
	cs, next, err := b.e.ProjectChats(id, cursor)
	out := make([]ui.Conversation, len(cs))
	for i, c := range cs {
		out[i] = ui.Conversation(c)
	}
	return out, next, uiErr(err)
}

func (b backend) AddProjectFile(id, path string) error { return uiErr(b.e.AddProjectFile(id, path)) }

func (b backend) AddProjectText(id, title, text string) error {
	return uiErr(b.e.AddProjectText(id, title, text))
}

func (b backend) RemoveProjectSource(id, fileID string) error {
	return uiErr(b.e.RemoveProjectSource(id, fileID))
}

func (b backend) NewInProject(id string) error { return uiErr(b.e.NewInProject(id)) }

func uiLibItem(i engine.LibraryItem) ui.LibraryItem { return ui.LibraryItem(i) }

func engLibItem(i ui.LibraryItem) engine.LibraryItem { return engine.LibraryItem(i) }

func (b backend) Library(q ui.LibraryQuery) ([]ui.LibraryItem, string, error) {
	items, next, err := b.e.Library(engine.LibraryQuery(q))
	out := make([]ui.LibraryItem, len(items))
	for i, it := range items {
		out[i] = uiLibItem(it)
	}
	return out, next, uiErr(err)
}

func (b backend) LibraryFolders(parent string) ([]ui.LibraryItem, error) {
	items, err := b.e.LibraryFolders(parent)
	out := make([]ui.LibraryItem, len(items))
	for i, it := range items {
		out[i] = uiLibItem(it)
	}
	return out, uiErr(err)
}

func (b backend) LibraryUsage() (ui.LibraryUsage, error) {
	u, err := b.e.LibraryUsage()
	out := ui.LibraryUsage{Plan: u.Plan, UsedBytes: u.UsedBytes, LimitBytes: u.LimitBytes, Uploaded: u.Uploaded, Generated: u.Generated, ByType: map[string]ui.LibraryTypeUsage{}}
	for k, v := range u.ByType {
		out.ByType[k] = ui.LibraryTypeUsage(v)
	}
	return out, uiErr(err)
}

func (b backend) CreateLibraryFolder(name, parent string) (ui.LibraryItem, error) {
	it, err := b.e.CreateLibraryFolder(name, parent)
	return uiLibItem(it), uiErr(err)
}

func (b backend) RenameLibraryFile(id, name string) error {
	return uiErr(b.e.RenameLibraryFile(id, name))
}

func (b backend) MoveLibraryFile(id, folder string) error {
	return uiErr(b.e.MoveLibraryFile(id, folder))
}

func (b backend) DeleteLibraryFolder(id string) error { return uiErr(b.e.DeleteLibraryFolder(id)) }

func (b backend) FavoriteLibraryFile(id string) (string, error) {
	fid, err := b.e.FavoriteLibraryFile(id)
	return fid, uiErr(err)
}

func (b backend) UnfavoriteLibraryFile(favoriteID string) error {
	return uiErr(b.e.UnfavoriteLibraryFile(favoriteID))
}

func (b backend) TrashLibraryFiles(items []ui.LibraryItem) error {
	in := make([]engine.LibraryItem, len(items))
	for i, it := range items {
		in[i] = engLibItem(it)
	}
	return uiErr(b.e.TrashLibraryFiles(in))
}

func (b backend) RestoreLibraryFile(id string) error { return uiErr(b.e.RestoreLibraryFile(id)) }

func (b backend) DeleteLibraryFileForever(item ui.LibraryItem) error {
	return uiErr(b.e.DeleteLibraryFileForever(engLibItem(item)))
}

func (b backend) UploadToLibrary(path string) error {
	_, err := b.e.UploadToLibrary(path)
	return uiErr(err)
}

func (b backend) DownloadLibraryFile(fileID string) ([]byte, error) {
	data, err := b.e.DownloadLibraryFile(fileID)
	return data, uiErr(err)
}
