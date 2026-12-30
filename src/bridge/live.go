package main

import (
	"cmp"
	"encoding/json"
	"path/filepath"
	"slices"
	"time"
)

const (
	staleAfter  = 15 * time.Minute
	liveRefresh = 4 * time.Minute
)

type usabilityMessage struct {
	Usability struct {
		Sites []string `json:"third_party_sites"`
	} `json:"usability"`
}

type liveState struct {
	guid   string
	ac, dc Counts
}

type LiveFile struct {
	path  string
	state []liveState
	at    time.Time
}

func (l *LiveFile) Write(stations []Station, now time.Time) (bool, error) {
	var state []liveState
	var msg usabilityMessage
	msg.Usability.Sites = []string{}
	for _, s := range stations {
		if s.Live && s.KnownStatus() {
			state = append(state, liveState{s.GUID(), s.AC, s.DC})
			msg.Usability.Sites = append(msg.Usability.Sites, EncodeUsability(s, now))
		}
	}
	slices.SortFunc(state, func(x, y liveState) int { return cmp.Compare(x.guid, y.guid) })
	if !l.at.IsZero() && now.Sub(l.at) < liveRefresh && slices.Equal(state, l.state) {
		return false, nil
	}
	raw, err := json.Marshal(msg)
	if err != nil {
		return false, err
	}
	if _, err := WriteIfChanged(l.path, raw); err != nil {
		return false, err
	}
	changed := len(state) != len(l.state) || l.at.IsZero()
	l.state, l.at = state, now
	return changed, nil
}

func NewLiveFile(dir string) *LiveFile {
	return &LiveFile{path: filepath.Join(dir, "charge_live.json")}
}
