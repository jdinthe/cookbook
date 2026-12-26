package web

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/jdinthe/cookbook/internal/photo"
)

// savePhotos stores the "photos" files of a multipart form on a recipe. It
// returns a message for the person if any photo couldn't be used.
func (s *Server) savePhotos(r *http.Request, recipeID int64) string {
	if r.MultipartForm == nil {
		return ""
	}
	var problems []string
	for _, fh := range r.MultipartForm.File["photos"] {
		if fh.Size == 0 {
			continue
		}
		f, err := fh.Open()
		if err != nil {
			problems = append(problems, fh.Filename+": "+err.Error())
			continue
		}
		data, err := io.ReadAll(f)
		f.Close()
		if err == nil {
			err = s.AddPhoto(r.Context(), recipeID, data)
		}
		if err != nil {
			slog.Warn("photo not added", "recipe", recipeID, "file", fh.Filename, "err", err)
			problems = append(problems, fh.Filename+": "+err.Error())
		}
	}
	if len(problems) == 0 {
		return ""
	}
	return "Some photos weren't added. " + strings.Join(problems, "; ")
}

// AddPhoto processes an image and adds it as the recipe's last photo.
func (s *Server) AddPhoto(ctx context.Context, recipeID int64, data []byte) error {
	res, err := photo.Process(data)
	if err != nil {
		return err
	}
	id, err := s.Store.AddPhoto(ctx, recipeID, res.Width, res.Height)
	if err != nil {
		return err
	}
	full, thumb := s.photoPaths(id)
	if err := writeFile(full, res.Full); err != nil {
		s.Store.DeletePhoto(ctx, id)
		return err
	}
	if err := writeFile(thumb, res.Thumb); err != nil {
		s.Store.DeletePhoto(ctx, id)
		removeQuiet(full)
		return err
	}
	return nil
}

func (s *Server) photoPaths(id int64) (full, thumb string) {
	dir := filepath.Join(s.DataDir, "photos")
	return filepath.Join(dir, fmt.Sprintf("%d.jpg", id)), filepath.Join(dir, fmt.Sprintf("%d_thumb.jpg", id))
}

func (s *Server) removePhotoFiles(id int64) {
	full, thumb := s.photoPaths(id)
	removeQuiet(full)
	removeQuiet(thumb)
}

// writeFile writes data next to path and renames it into place, so a crash
// never leaves half a file.
func writeFile(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".upload-*")
	if err != nil {
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o644); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func (s *Server) addPhotos(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r)
	r.Body = http.MaxBytesReader(w, r.Body, maxUpload)
	target := fmt.Sprintf("/recipes/%d", id)
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		http.Redirect(w, r, withMsg(back(r, target), "error", "The upload was too large or broken."), http.StatusSeeOther)
		return
	}
	target = back(r, target)
	if msg := s.savePhotos(r, id); msg != "" {
		target = withMsg(target, "error", msg)
	}
	http.Redirect(w, r, target, http.StatusSeeOther)
}

func (s *Server) deletePhoto(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r)
	recipeID, err := s.Store.PhotoRecipe(r.Context(), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.Store.DeletePhoto(r.Context(), id); err != nil {
		s.fail(w, r, err)
		return
	}
	s.removePhotoFiles(id)
	http.Redirect(w, r, back(r, fmt.Sprintf("/recipes/%d/edit", recipeID)), http.StatusSeeOther)
}

// movePhoto moves a photo one place earlier ("left"), later ("right"), or to
// the front ("cover").
func (s *Server) movePhoto(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, _ := pathID(r)
	recipeID, err := s.Store.PhotoRecipe(ctx, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	rec, err := s.Store.Get(ctx, recipeID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	ids := make([]int64, len(rec.Photos))
	at := -1
	for i, p := range rec.Photos {
		ids[i] = p.ID
		if p.ID == id {
			at = i
		}
	}
	switch r.FormValue("dir") {
	case "left":
		if at > 0 {
			ids[at-1], ids[at] = ids[at], ids[at-1]
		}
	case "right":
		if at >= 0 && at < len(ids)-1 {
			ids[at+1], ids[at] = ids[at], ids[at+1]
		}
	case "cover":
		if at > 0 {
			copy(ids[1:at+1], ids[:at])
			ids[0] = id
		}
	}
	if err := s.Store.OrderPhotos(ctx, recipeID, ids); err != nil {
		s.fail(w, r, err)
		return
	}
	http.Redirect(w, r, back(r, fmt.Sprintf("/recipes/%d/edit", recipeID)), http.StatusSeeOther)
}

// photoFile serves /photos/12.jpg and /photos/12_thumb.jpg.
func (s *Server) photoFile(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSuffix(r.PathValue("file"), ".jpg")
	thumb := strings.HasSuffix(name, "_thumb")
	id, err := strconv.ParseInt(strings.TrimSuffix(name, "_thumb"), 10, 64)
	if err != nil || id <= 0 {
		http.NotFound(w, r)
		return
	}
	full, small := s.photoPaths(id)
	path := full
	if thumb {
		path = small
	}
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		http.NotFound(w, r)
		return
	} else if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	// Photo ids are never reused and photos never change, so browsers can
	// keep them.
	w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	w.Header().Set("Content-Type", "image/jpeg")
	http.ServeContent(w, r, "", st.ModTime(), f)
}
