package web

import (
	"net/http"
	"strings"
	"sync"
)

// Jar holds the cookies of one login. It is used instead of Go's own jar because that one cannot be saved.
type Jar struct {
	mu     sync.Mutex
	names  []string // in the order they came, so that the header does not change from request to request
	values map[string]string
	// changed is called after TikTok renewed a cookie, without the lock.
	changed func()
}

// NewJar reads the value of a Cookie header. changed may be nil.
func NewJar(header string, changed func()) *Jar {
	j := &Jar{values: map[string]string{}, changed: changed}
	for part := range strings.SplitSeq(header, ";") {
		name, value, ok := strings.Cut(strings.TrimSpace(part), "=")
		if ok && name != "" {
			j.set(name, value)
		}
	}
	return j
}

func (j *Jar) set(name, value string) bool {
	old, known := j.values[name]
	if known && old == value {
		return false
	}
	if !known {
		j.names = append(j.names, name)
	}
	j.values[name] = value
	return true
}

// Header is the value of the Cookie header now.
func (j *Jar) Header() string {
	j.mu.Lock()
	defer j.mu.Unlock()
	parts := make([]string, len(j.names))
	for i, name := range j.names {
		parts[i] = name + "=" + j.values[name]
	}
	return strings.Join(parts, "; ")
}

// Get is the value of one cookie, or "".
func (j *Jar) Get(name string) string {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.values[name]
}

// renew takes the cookies of an answer. Deletions are left out: one odd answer must not end the login.
func (j *Jar) renew(cookies []*http.Cookie) {
	renewed := false
	j.mu.Lock()
	for _, c := range cookies {
		if c.Value != "" && c.MaxAge >= 0 {
			renewed = j.set(c.Name, c.Value) || renewed
		}
	}
	j.mu.Unlock()
	if renewed && j.changed != nil {
		j.changed()
	}
}
