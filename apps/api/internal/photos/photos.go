// Package photos keeps uploaded profile photos in a Cloud Storage bucket of
// their own, so user.image holds a short link instead of the whole picture.
package photos

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Path is where the web app serves a stored photo. user.image holds Path plus
// the photo's name.
const Path = "/api/photo/"

// dir starts every key, so no name can reach anything else in the bucket.
const dir = "photos/"

// A name is whose photo it is, 128 random bits, and the type.
var namePattern = regexp.MustCompile(`^([0-9a-f]{16})-[A-Z2-7]{26}\.(jpg|png|webp)$`)

var contentTypes = map[string]string{"jpg": "image/jpeg", "png": "image/png", "webp": "image/webp"}

// ErrNotImage is the error of Save for bytes that are not a JPEG, PNG or WebP.
var ErrNotImage = errors.New("photos: not a JPEG, PNG or WebP")

// owner is the part of a name that says whose photo it is.
// docs/operations/data-retention.md works it out in shell, so keep them in step.
func owner(userID string) string {
	sum := sha256.Sum256([]byte(userID))
	return hex.EncodeToString(sum[:8])
}

// Save stores data as a new photo of the user and returns the link to put in
// user.image. Every save makes a new name, so the bytes behind a link never
// change.
func Save(ctx context.Context, store Store, userID string, data []byte) (string, error) {
	sniffed := http.DetectContentType(data)
	for ext, contentType := range contentTypes {
		if sniffed != contentType {
			continue
		}
		name := owner(userID) + "-" + rand.Text() + "." + ext
		if err := store.Put(ctx, dir+name, contentType, data); err != nil {
			return "", err
		}
		return Path + name, nil
	}
	return "", ErrNotImage
}

// Release deletes the photo behind old, once the user's image has changed from
// old to current. Call it after the row is written, so a delete that fails
// leaves an unused object and never a broken photo.
//
// It only deletes a photo saved for this user. Anyone can put any link in their
// own profile, and that must not remove somebody else's photo.
func Release(ctx context.Context, store Store, userID string, old *string, current string) {
	if store == nil || old == nil || *old == current {
		return
	}
	name, ok := strings.CutPrefix(*old, Path)
	if m := namePattern.FindStringSubmatch(name); !ok || m == nil || m[1] != owner(userID) {
		return
	}
	// The row is already written, so a closed tab must not leave the old photo
	// reachable. A name is never used twice, which makes trying again safe.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	var err error
	for _, wait := range []time.Duration{0, 200 * time.Millisecond, time.Second} {
		time.Sleep(wait)
		if err = store.Delete(ctx, dir+name); err == nil {
			return
		}
	}
	slog.Error("old photo delete failed", "err", err)
}

// Serve answers GET /files/photo/{name}. It reads the bucket and nothing else,
// so showing a photo never wakes the database. That means no sign-in check: the
// name is the permission, and it is only handed out where the photo itself was.
func Serve(w http.ResponseWriter, r *http.Request, store Store, name string) {
	m := namePattern.FindStringSubmatch(name)
	if m == nil {
		http.NotFound(w, r)
		return
	}
	if store == nil {
		http.Error(w, "Photos are unavailable.", http.StatusServiceUnavailable)
		return
	}
	data, err := store.Get(r.Context(), dir+name)
	if errors.Is(err, ErrNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		slog.Error("photo read failed", "err", err)
		http.Error(w, "Photos are unavailable.", http.StatusBadGateway)
		return
	}
	h := w.Header()
	h.Set("Content-Type", contentTypes[m[2]])
	h.Set("Content-Length", strconv.Itoa(len(data)))
	h.Set("X-Content-Type-Options", "nosniff")
	// private: a browser keeps it for a year, but no shared cache holds a copy
	// that would outlive a photo its owner has replaced.
	h.Set("Cache-Control", "private, max-age=31536000, immutable")
	_, _ = w.Write(data)
}
