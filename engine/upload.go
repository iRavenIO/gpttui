package engine

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Uploading without the page's file input: the same three requests the
// web app makes (measured 2026-10-12): POST /backend-api/files gives an
// address, the bytes are PUT to it, and process_upload_stream indexes the
// file. The bytes go through the page (base64), so there is a limit.

// maxRESTUpload is the largest file sent this way.
const maxRESTUpload = 20 << 20

type uploadTarget struct {
	useCase string // "my_files" (Library) or "gizmo" (project source)
	project string
	library bool
}

func mimeOf(name string) string {
	if t := mime.TypeByExtension(strings.ToLower(filepath.Ext(name))); t != "" {
		t, _, _ = strings.Cut(t, ";")
		return t
	}
	return "application/octet-stream"
}

// uploadBytes puts a file in ChatGPT's store and returns its file id.
func (e *Engine) uploadBytes(name string, data []byte, t uploadTarget) (string, error) {
	if len(data) == 0 {
		return "", errors.New("the file is empty")
	}
	if len(data) > maxRESTUpload {
		return "", fmt.Errorf("%s is larger than %d MB, which gpttui sends this way", name, maxRESTUpload>>20)
	}
	mt := mimeOf(name)
	req := map[string]any{
		"file_name": name, "file_size": len(data), "mime_type": mt, "use_case": t.useCase,
		"reset_rate_limits": false, "supports_direct_azure_multipart": true, "timezone_offset_min": tzOffsetMin(),
	}
	if t.library {
		req["store_in_library"] = true
		req["library_persistence_mode"] = "required"
		req["upload_source"] = "codex_library_upload"
		req["entry_surface"] = "codex_library_upload"
		req["client_resolved_mime_type"] = mt
		req["mime_resolution_source"] = "filename_extension"
	}
	if t.project != "" {
		req["gizmo_id"] = t.project
	}
	body, err := e.call("request", 60*time.Second, "POST", "/backend-api/files", toJSON(req))
	if err != nil {
		return "", err
	}
	var made struct {
		Status    string `json:"status"`
		FileID    string `json:"file_id"`
		UploadURL string `json:"upload_url"`
	}
	if json.Unmarshal([]byte(body), &made) != nil || made.FileID == "" || made.UploadURL == "" {
		return "", errors.New("ChatGPT gave no place to put the file")
	}
	if _, err := e.call("put", 5*time.Minute, made.UploadURL, mt, base64.StdEncoding.EncodeToString(data)); err != nil {
		return "", err
	}
	proc := map[string]any{"file_id": made.FileID, "file_name": name, "mime_type": mt, "use_case": t.useCase, "index_for_retrieval": true}
	if t.library {
		proc["entry_surface"] = "codex_library_upload"
		proc["upload_source"] = "codex_library_upload"
		proc["library_persistence_mode"] = "required"
		proc["metadata"] = map[string]any{"store_in_library": true}
	}
	if t.project != "" {
		proc["gizmo_id"] = t.project
		proc["entry_surface"] = "project_sources"
	}
	res, err := e.call("request", 3*time.Minute, "POST", "/backend-api/files/process_upload_stream", toJSON(proc))
	if err != nil {
		return "", err
	}
	if !strings.Contains(res, "file_ready") && !strings.Contains(res, "completed") && !strings.Contains(res, "success") {
		return "", errors.New("ChatGPT did not finish processing " + name)
	}
	return made.FileID, nil
}

func tzOffsetMin() int {
	_, off := time.Now().Zone()
	return -off / 60
}

func readUploadable(path string) (string, []byte, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", nil, fmt.Errorf("%s is not a usable path", path)
	}
	st, err := os.Stat(abs)
	switch {
	case err != nil:
		return "", nil, fmt.Errorf("%s does not exist or cannot be read", path)
	case !st.Mode().IsRegular():
		return "", nil, fmt.Errorf("%s is not a regular file", path)
	case st.Size() > maxRESTUpload:
		return "", nil, fmt.Errorf("%s is larger than %d MB, which gpttui sends this way", path, maxRESTUpload>>20)
	}
	b, err := os.ReadFile(abs)
	return filepath.Base(abs), b, err
}

// UploadToLibrary puts a local file in the Library (nothing is shared).
func (e *Engine) UploadToLibrary(path string) (fileID string, err error) {
	name, data, err := readUploadable(path)
	if err != nil {
		return "", err
	}
	return e.uploadBytes(name, data, uploadTarget{useCase: "my_files", library: true})
}

// AddProjectFile adds a local file to a project's sources.
func (e *Engine) AddProjectFile(projectID, path string) error {
	if err := CheckProjectID(projectID); err != nil {
		return err
	}
	name, data, err := readUploadable(path)
	if err != nil {
		return err
	}
	return e.addProjectSource(projectID, name, data)
}

// AddProjectText adds a pasted text to a project's sources; the title
// becomes the file name (NAME.txt).
func (e *Engine) AddProjectText(projectID, title, text string) error {
	if err := CheckProjectID(projectID); err != nil {
		return err
	}
	title = strings.TrimSpace(title)
	if title == "" || strings.ContainsAny(title, "/\\") {
		return errors.New("a source needs a title without slashes")
	}
	if strings.TrimSpace(text) == "" {
		return errors.New("a source needs some text")
	}
	return e.addProjectSource(projectID, strings.TrimSuffix(title, ".txt")+".txt", []byte(text))
}

func (e *Engine) addProjectSource(projectID, name string, data []byte) error {
	id, err := e.uploadBytes(name, data, uploadTarget{useCase: "gizmo", project: projectID})
	if err != nil {
		return err
	}
	files := []map[string]any{{"file_id": id, "name": name, "size": len(data), "type": mimeOf(name), "location": "fs", "last_modified": time.Now().UnixMilli()}}
	_, err = e.call("request", 60*time.Second, "POST", "/backend-api/projects/"+url.PathEscape(projectID)+"/files", toJSON(map[string]any{"files": files}))
	return err
}
