package engine

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

// maxUpload is the largest file ChatGPT takes.
const maxUpload = 512 << 20

// uploadWait is how long the page may take to finish the uploads.
var uploadWait = 2 * time.Minute

// uploadQuiet is how long no upload may start or end, with every file shown
// and Send enabled, before the files count as ready even if the page made
// fewer upload requests than files (some file types skip that request).
var uploadQuiet = 3 * time.Second

// clearWait is how long clearAttached may take to take the files off.
var clearWait = 5 * time.Second

// checkFiles makes the paths absolute and refuses a file that is missing,
// not a regular file or too big, before anything is touched.
func checkFiles(files []string) ([]string, error) {
	out := make([]string, 0, len(files))
	for _, f := range files {
		abs, err := filepath.Abs(f)
		if err != nil {
			return nil, fmt.Errorf("%s is not a usable path", f)
		}
		st, err := os.Stat(abs)
		switch {
		case err != nil:
			return nil, fmt.Errorf("%s does not exist or cannot be read", f)
		case !st.Mode().IsRegular():
			return nil, fmt.Errorf("%s is not a regular file", f)
		case st.Size() > maxUpload:
			return nil, fmt.Errorf("%s is larger than 512 MB, which ChatGPT does not take", f)
		}
		out = append(out, abs)
	}
	return out, nil
}

// CheckFiles says whether every path can be sent, in a plain sentence when
// one cannot. The CLI asks it before it starts the browser.
func CheckFiles(files []string) error {
	_, err := checkFiles(files)
	return err
}

// uploadHookJS counts the page's own upload requests in window.__gu:
// started and done (the response body read to its end) for
// process_upload_stream, and fail (the HTTP status) for a refused upload
// or file registration. Installed once on the loaded page, before the
// files are attached; it only reads what the page does.
const uploadHookJS = `(()=>{if(window.__gu)return;const g=window.__gu={started:0,done:0,fail:0};const of=window.fetch;window.fetch=async function(...a){const r=await of.apply(this,a);try{const q=a[0];const u=String(q&&q.url||q);const me=String(a[1]&&a[1].method||q&&q.method||'GET').toUpperCase();const p=new URL(u,location.href).pathname;if(me==='POST'&&/\/backend-api\/files(\/process_upload_stream)?$/.test(p)){const up=/process_upload_stream$/.test(p);if(!r.ok){g.fail=r.status;if(up)g.done++}else if(up){g.started++;(async()=>{try{const rd=r.clone().body.getReader();for(;;){const x=await rd.read();if(x.done)break}}catch(e){}g.done++})()}}}catch(e){}return r;};})()`

// uploadResetJS zeroes the counters before a set of files is attached.
const uploadResetJS = `(()=>{const g=window.__gu;if(!g)return false;g.started=0;g.done=0;g.fail=0;return true})()`

// uploadStateJS reports the uploads and whether every file is on the
// composer (its name in the form, or for a picture, which shows only a
// thumbnail, its "Remove NAME" button) and the Send button of that form is
// enabled. The page also keeps a hidden composer whose Send never enables.
// ChatGPT may rename a file when it finishes the upload ("Pasted text.txt"
// becomes "Pasted text(20261012-151619).txt"), so a name matches with or
// without a "(...)" tag before the extension.
func uploadStateJS(names []string) string {
	q, _ := json.Marshal(names)
	return `(()=>{const g=window.__gu||{started:0,done:0,fail:0};const f=` + formJS + `;const t=f?f.textContent:'';const r=f||document;const b=r.querySelector('button[aria-label="Send"]')||r.querySelector('[data-testid="send-button"]')||r.querySelector('button[type=submit]');return JSON.stringify({started:g.started,done:g.done,fail:g.fail,names:` + string(q) + `.every(n=>{const i=n.lastIndexOf('.');const st=i>0?n.slice(0,i):n,ex=i>0?n.slice(i):'';const re=new RegExp(st.replace(/[.*+?^${}()|[\]\\]/g,'\\$&')+'(\\([^)]*\\))?'+ex.replace(/[.*+?^${}()|[\]\\]/g,'\\$&'));return re.test(t)||(f&&[...f.querySelectorAll('[aria-label]')].some(x=>{const a=x.getAttribute('aria-label')||'';return a.startsWith('Remove ')&&re.test(a)}))}),send:!!(b&&!b.disabled)})})()`
}

type uploadState struct {
	Started, Done, Fail int
	Names, Send         bool
}

// attach puts the files on the composer through the any-file input (the
// one with an empty accept), like a person choosing them, and waits until
// the page shows every file and no upload is running.
func (e *Engine) attach(paths []string, stopped <-chan struct{}) error {
	if _, err := e.c.eval(uploadHookJS, 5*time.Second); err != nil {
		return err
	}
	if _, err := e.c.eval(uploadResetJS, 5*time.Second); err != nil {
		return err
	}
	input, err := e.fileInput()
	if err != nil {
		return err
	}
	_, err = e.c.call("DOM.setFileInputFiles", map[string]any{"files": paths, "objectId": input}, 30*time.Second)
	e.c.call("Runtime.releaseObject", map[string]any{"objectId": input}, 5*time.Second)
	if err != nil {
		return err
	}
	names := make([]string, len(paths))
	for i, p := range paths {
		names[i] = filepath.Base(p)
	}
	deadline := time.Now().Add(uploadWait)
	lastStarted, lastDone, lastChange := -1, -1, time.Now()
	for {
		if stoppedNow(stopped) {
			return ErrStopped
		}
		raw, err := e.c.eval(uploadStateJS(names), 5*time.Second)
		if err != nil {
			return err
		}
		var s uploadState
		var js string
		if json.Unmarshal(raw, &js) != nil || json.Unmarshal([]byte(js), &s) != nil {
			return errors.New("could not read the state of the upload")
		}
		switch {
		case s.Fail == 429:
			return errors.New("ChatGPT's file upload limit is reached for now")
		case s.Fail != 0:
			return fmt.Errorf("ChatGPT refused the upload (HTTP %d)", s.Fail)
		}
		if s.Started != lastStarted || s.Done != lastDone {
			lastStarted, lastDone, lastChange = s.Started, s.Done, time.Now()
		}
		if s.Names && s.Send && s.Done >= s.Started {
			if s.Done >= len(paths) || time.Since(lastChange) >= uploadQuiet {
				return nil
			}
		}
		if time.Now().After(deadline) {
			logf("upload timed out: %d of %d started, %d done, names shown %t, send enabled %t", s.Started, len(paths), s.Done, s.Names, s.Send)
			return errors.New("the upload did not finish in 2 minutes")
		}
		select {
		case <-stopped:
			return ErrStopped
		case <-time.After(300 * time.Millisecond):
		}
	}
}

// composerDirty says whether the composer holds text or file tiles.
func (e *Engine) composerDirty() (bool, error) {
	s, err := e.composerState()
	return s.Tiles > 0 || s.Text > 0, err
}

// composerState counts the composer's file tiles and the letters of its text.
func (e *Engine) composerState() (s struct{ Tiles, Text int }, err error) {
	raw, err := e.c.eval(composerStateJS, 5*time.Second)
	if err != nil {
		return s, err
	}
	var js string
	if json.Unmarshal(raw, &js) != nil || json.Unmarshal([]byte(js), &s) != nil {
		return s, errors.New("could not read the ChatGPT message box")
	}
	return s, nil
}

// clearAttached takes every file off the composer and empties its text,
// then checks that both are gone.
func (e *Engine) clearAttached() error {
	for deadline := time.Now().Add(clearWait); ; {
		raw, err := e.c.eval(removeFilesJS, 5*time.Second)
		if err != nil {
			return err
		}
		if string(raw) == "0" {
			break
		}
		if time.Now().After(deadline) {
			return errors.New("could not take the files off the ChatGPT message box")
		}
		time.Sleep(200 * time.Millisecond)
	}
	if err := e.clearComposer(); err != nil {
		return err
	}
	for i := 0; ; i++ {
		dirty, err := e.composerDirty()
		if err != nil {
			return err
		}
		if !dirty {
			return nil
		}
		if i >= 5 {
			return errors.New("could not empty the ChatGPT message box")
		}
		time.Sleep(200 * time.Millisecond)
		if err := e.clearComposer(); err != nil {
			return err
		}
	}
}

// fileInputJS finds the any-file input (no accept, or an empty one) of the
// visible composer. The page also keeps a hidden composer with its own
// inputs; a file put there never shows on the visible one.
const fileInputJS = `(()=>{const f=` + formJS + `;return f&&[...f.querySelectorAll('input[type=file]')].find(i=>!i.getAttribute('accept'))||null})()`

// fileInput is the remote object of the any-file input of the composer.
func (e *Engine) fileInput() (string, error) {
	raw, err := e.c.call("Runtime.evaluate", map[string]any{"expression": fileInputJS}, 10*time.Second)
	var out struct {
		Result struct {
			ObjectID string `json:"objectId"`
		} `json:"result"`
	}
	if err != nil || json.Unmarshal(raw, &out) != nil {
		return "", errors.New("could not read the ChatGPT page to attach a file")
	}
	if out.Result.ObjectID == "" {
		return "", errors.New("ChatGPT has no file input on this page")
	}
	return out.Result.ObjectID, nil
}

var fileIDRE = regexp.MustCompile(`^file[-_][A-Za-z0-9]+$`)

// Image returns the bytes of a picture ChatGPT showed (a chart, a made
// image or an upload), by its file id.
func (e *Engine) Image(fileID string) ([]byte, error) {
	if !fileIDRE.MatchString(fileID) {
		return nil, errors.New("not a ChatGPT file id")
	}
	b64, err := e.call("image", 120*time.Second, fileID)
	if err != nil {
		return nil, err
	}
	b, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		return nil, errors.New("ChatGPT sent an image gpttui could not read")
	}
	return b, nil
}
