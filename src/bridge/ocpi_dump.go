package main

import (
	"cmp"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"
)

type OCPIDump struct {
	Locations string
	Tariffs   string
	Area      *BBox
	RadiusKM  float64

	tariffs   []ocpiTariff
	tariffsAt time.Time
}

func readDump[T any](ctx context.Context, address string, keep func(T) bool) ([]T, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "charge-bridge")
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("ocpi dump: %s", res.Status)
	}
	body, err := gzip.NewReader(res.Body)
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(body)
	if start, err := dec.Token(); err != nil {
		return nil, err
	} else if start != json.Delim('[') {
		return nil, errors.New("ocpi dump: expected a list")
	}
	var out []T
	for dec.More() {
		var item T
		if err := dec.Decode(&item); err != nil {
			return nil, err
		}
		if keep(item) {
			out = append(out, item)
		}
	}
	_, err = dec.Token()
	return out, err
}

func (o *OCPIDump) radius() float64 {
	return cmp.Or(o.RadiusKM, 60)
}

func (o *OCPIDump) Fetch(ctx context.Context, b BBox) ([]Station, error) {
	b = b.Within(o.radius())
	if !b.Reaches(o.Area) {
		return nil, nil
	}
	locations, err := readDump(ctx, o.Locations, func(l ocpiLocation) bool {
		lat, _ := strconv.ParseFloat(l.Coordinates.Latitude, 64)
		lng, _ := strconv.ParseFloat(l.Coordinates.Longitude, 64)
		return lat >= b.South && lat <= b.North && lng >= b.West && lng <= b.East
	})
	if err != nil {
		return nil, err
	}
	if o.Tariffs != "" && time.Since(o.tariffsAt) > 24*time.Hour {
		if tariffs, err := readDump(ctx, o.Tariffs, func(ocpiTariff) bool { return true }); err == nil {
			o.tariffs, o.tariffsAt = tariffs, time.Now()
		}
	}
	return fromOCPI(o.Locations, locations, o.tariffs), nil
}
