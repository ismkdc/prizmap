package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"slices"
	"syscall"
	"time"
)

type Config struct {
	DataDir       string
	CacheDir      string
	Lat, Lng      float64
	RadiusKM      float64
	PollSeconds   int
	StaticHours   int
	MaxStations   int
	ShowOperators []string
	HideOperators []string
	FollowCar     bool
	MemoryMB      int64
	OCMKey        string
	OCMFile       string
	OverpassURL   string
	OCPI          []OCPI
	OCPIDumps     []OCPIDump
	EPDK          *EPDK
	LogosFile     string
	Files         []string
}

func loadConfig(path string) (Config, error) {
	c := Config{
		DataDir: "/home/tesla/.Tesla/data", RadiusKM: 150, PollSeconds: 120, StaticHours: 24, MaxStations: 3000,
		CacheDir: "/home/tesla/.Tesla/data/charge-bridge", MemoryMB: 64,
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return c, err
	}
	if err := json.Unmarshal(raw, &c); err != nil {
		return c, fmt.Errorf("%s: %w", path, err)
	}
	if c.PollSeconds < 30 || c.RadiusKM <= 0 {
		return c, errors.New("PollSeconds must be at least 30 and RadiusKM positive")
	}
	return c, nil
}

func (c Config) sources() []Source {
	var out []Source
	for i := range c.OCPIDumps {
		out = append(out, &c.OCPIDumps[i])
	}
	for _, o := range c.OCPI {
		out = append(out, o)
	}
	if c.EPDK != nil {
		out = append(out, c.EPDK)
	}
	for _, f := range c.Files {
		out = append(out, File{f})
	}
	if c.OCMFile != "" {
		out = append(out, OCMFile{c.OCMFile})
	}
	if c.OCMKey != "" {
		out = append(out, OCM{c.OCMKey})
	}
	if c.OverpassURL != "" {
		out = append(out, OSM{c.OverpassURL})
	}
	return out
}

type snapshot struct {
	stations []Station
	center   Station
	at       time.Time
	failures int
	retryAt  time.Time
}

type published struct {
	at     time.Time
	center Station
	count  int
	live   bool
}

type Bridge struct {
	cfg       Config
	sources   []Source
	last      []snapshot
	center    Station
	saved     Station
	lost      bool
	partial   bool
	started   time.Time
	published published
	logos     Logos
	live      *LiveFile
}

func NewBridge(c Config) *Bridge {
	s := c.sources()
	b := &Bridge{cfg: c, sources: s, last: make([]snapshot, len(s)), center: Station{Lat: c.Lat, Lng: c.Lng}, live: NewLiveFile(c.DataDir), started: time.Now()}
	var center point
	if c.FollowCar && readCache(c.CacheDir, cacheCenter, &center) {
		if at := (Station{Key: "vehicle", Lat: center.Lat, Lng: center.Lng}); at.Valid() {
			b.center, b.saved = at, at
		}
	}
	if c.EPDK != nil {
		c.EPDK.Restore(c.CacheDir)
	}
	if c.LogosFile != "" {
		logos, err := LoadLogos(c.LogosFile)
		if err != nil {
			log.Printf("logos: %v", err)
		}
		b.logos = logos
	}
	return b
}

func (b *Bridge) fresh(src Source, last snapshot, now time.Time) bool {
	switch src := src.(type) {
	case *OCPIDump:
		return !last.at.IsZero() && now.Sub(last.at) < 5*time.Minute &&
			distance(last.center, b.center) < src.radius()*1000/3
	case OCM, OCMFile, OSM:
		return !last.at.IsZero() &&
			now.Sub(last.at) < time.Duration(b.cfg.StaticHours)*time.Hour &&
			distance(last.center, b.center) < b.cfg.RadiusKM*1000/3
	}
	return false
}

func guard(run func() error) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("panic: %v\n%s", r, debug.Stack())
		}
	}()
	return run()
}

func backoff(failures int, limit time.Duration) time.Duration {
	return min(30*time.Second<<min(max(failures-1, 0), 10), limit)
}

func withoutLive(stations []Station) []Station {
	out := slices.Clone(stations)
	for i := range out {
		out[i].Live = false
	}
	return out
}

func (b *Bridge) locate(ctx context.Context) {
	if !b.cfg.FollowCar {
		return
	}
	lat, lng, err := VehicleLocation(ctx, b.cfg.DataDir)
	if err != nil {
		if !b.lost {
			log.Printf("vehicle location: %v", err)
		}
		b.lost = true
		return
	}
	b.lost = false
	b.center = Station{Lat: lat, Lng: lng}
	if distance(b.center, b.saved) > 2000 {
		writeCache(b.cfg.CacheDir, cacheCenter, point{lat, lng})
		b.saved = b.center
	}
}

func (b *Bridge) collect(ctx context.Context) ([][]Station, error) {
	box := Around(b.center.Lat, b.center.Lng, b.cfg.RadiusKM)
	groups := make([][]Station, len(b.sources))
	known := 0
	b.partial = false
	for i, src := range b.sources {
		last := &b.last[i]
		now := time.Now()
		if !b.fresh(src, *last, now) && !now.Before(last.retryAt) {
			var stations []Station
			err := guard(func() (err error) {
				stations, err = src.Fetch(ctx, box)
				return err
			})
			if err != nil {
				last.failures++
				last.retryAt = time.Now().Add(backoff(last.failures, 10*time.Minute))
				log.Printf("source %T: %v", src, err)
			} else {
				*last = snapshot{stations: stations, center: b.center, at: time.Now()}
			}
		}
		if last.at.IsZero() {
			b.partial = true
			continue
		}
		known++
		groups[i] = last.stations
		if time.Since(last.at) > staleAfter {
			groups[i] = withoutLive(last.stations)
		}
	}
	if known == 0 {
		return nil, errors.New("no source answered")
	}
	return groups, nil
}

func (b *Bridge) due(next published) bool {
	last := b.published
	return last.at.IsZero() || next.at.Sub(last.at) >= 30*time.Minute || next.live && !last.live ||
		abs(next.count-last.count)*50 > last.count || distance(next.center, last.center) > 10000
}

func abs(n int) int {
	return max(n, -n)
}

func (b *Bridge) Refresh(ctx context.Context) error {
	b.locate(ctx)
	groups, err := b.collect(ctx)
	if err != nil {
		return err
	}
	now := time.Now()
	all := Nearest(FilterOperators(Merge(groups...), b.cfg.ShowOperators, b.cfg.HideOperators), b.center, b.cfg.MaxStations)
	PrioritizeFastLive(all, b.center, 15)
	if changed, err := b.live.Write(all, now); err != nil {
		log.Printf("live: %v", err)
	} else if changed {
		log.Printf("live=%d", len(b.live.state))
	}
	next := published{at: now, center: b.center, count: len(all), live: slices.ContainsFunc(all, func(s Station) bool { return s.Live })}
	if len(all) == 0 && b.published.at.IsZero() {
		return errors.New("no stations nearby")
	}
	if !b.due(next) {
		return nil
	}
	if b.partial && b.published.at.IsZero() && time.Since(b.started) < 30*time.Minute && b.hasOutput() {
		return errors.New("keeping the previous station file until every source answers")
	}
	if err := b.publish(all, now); err != nil {
		return err
	}
	b.published = next
	debug.FreeOSMemory()
	return nil
}

func (b *Bridge) output() string {
	return filepath.Join(b.cfg.DataDir, "charge_stations.json")
}

func (b *Bridge) hasOutput() bool {
	info, err := os.Stat(b.output())
	return err == nil && info.Size() > 0
}

func (b *Bridge) publish(all []Station, now time.Time) error {
	if pins := b.logos.Apply(all); b.logos != nil {
		if _, err := WriteIfChanged(filepath.Join(b.cfg.DataDir, "charge_pins.txt"), pins); err != nil {
			log.Printf("pins: %v", err)
		}
	}
	doc, err := BuildPlaces(all, now)
	if err != nil {
		return err
	}
	path := b.output()
	changed, err := WriteIfChanged(path, doc)
	if err == nil {
		log.Printf("stations=%d changed=%t file=%s", len(all), changed, path)
	}
	return err
}

func main() {
	path := flag.String("config", "/home/tesla/charge-bridge/config.json", "")
	once := flag.Bool("once", false, "")
	flag.Parse()
	cfg, err := loadConfig(*path)
	if err != nil {
		log.Fatal(err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	debug.SetGCPercent(50)
	if cfg.MemoryMB > 0 {
		debug.SetMemoryLimit(cfg.MemoryMB << 20)
	}
	clearTemporary(cfg.DataDir, cfg.CacheDir)
	bridge := NewBridge(cfg)
	refresh := func() error {
		return guard(func() error { return bridge.Refresh(ctx) })
	}
	if *once {
		if err := refresh(); err != nil {
			log.Fatal(err)
		}
		return
	}
	ticker := time.NewTicker(time.Duration(cfg.PollSeconds) * time.Second)
	defer ticker.Stop()
	for {
		if err := refresh(); err != nil && ctx.Err() == nil {
			log.Print(err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
