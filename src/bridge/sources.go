package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

type Source interface {
	Fetch(ctx context.Context, box BBox) ([]Station, error)
}

var client = &http.Client{Timeout: 90 * time.Second}

type StatusError struct {
	Host string
	Code int
}

func (e StatusError) Error() string {
	return fmt.Sprintf("%s: %d %s", e.Host, e.Code, http.StatusText(e.Code))
}

func getJSON(req *http.Request, out any) error {
	if req.Header.Get("User-Agent") == "" {
		req.Header.Set("User-Agent", "charge-bridge/1.0")
	}
	req.Header.Set("Accept", "application/json")
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return StatusError{req.URL.Host, res.StatusCode}
	}
	return json.NewDecoder(io.LimitReader(res.Body, 64<<20)).Decode(out)
}

func firstOf(values ...string) string {
	for _, v := range values {
		if v = strings.TrimSpace(v); v != "" {
			return v
		}
	}
	return ""
}

var pricePattern = regexp.MustCompile(`(?i)(\d+(?:[.,]\d+)?)\s*(₺|TL|TRY|€|EUR|£|GBP|\$|USD)\s*(?:/|per)\s*kWh`)

var currencies = map[string]string{
	"₺": "TRY", "TL": "TRY", "TRY": "TRY", "€": "EUR", "EUR": "EUR",
	"£": "GBP", "GBP": "GBP", "$": "USD", "USD": "USD",
}

func ParsePrice(text string) *Price {
	m := pricePattern.FindStringSubmatch(text)
	if m == nil {
		return nil
	}
	v, err := strconv.ParseFloat(strings.Replace(m[1], ",", ".", 1), 64)
	if err != nil || v <= 0 {
		return nil
	}
	return &Price{Currency: currencies[strings.ToUpper(m[2])], PerKWh: v}
}

type OCM struct{ Key string }

type ocmPOI struct {
	ID             int
	NumberOfPoints int
	UsageCost      string
	OperatorInfo   *struct{ Title, WebsiteURL, PhonePrimaryContact string }
	UsageType      *struct{ Title string }
	StatusType     *struct{ IsOperational *bool }
	AddressInfo    struct {
		Title, AddressLine1, Town, StateOrProvince, AccessComments string
		Latitude, Longitude                                        float64
		Country                                                    *struct{ Title string }
	}
	Connections []struct {
		PowerKW       float64
		Quantity      int
		CurrentTypeID int
	}
}

func (o OCM) Fetch(ctx context.Context, b BBox) ([]Station, error) {
	q := url.Values{
		"output": {"json"}, "maxresults": {"10000"}, "verbose": {"false"},
		"boundingbox": {fmt.Sprintf("(%f,%f),(%f,%f)", b.South, b.West, b.North, b.East)},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.openchargemap.io/v3/poi?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-API-Key", o.Key)
	var pois []ocmPOI
	if err := getJSON(req, &pois); err != nil {
		return nil, err
	}
	return fromOCM(pois), nil
}

type OCMFile struct{ Path string }

func (o OCMFile) Fetch(_ context.Context, b BBox) ([]Station, error) {
	raw, err := os.ReadFile(o.Path)
	if err != nil {
		return nil, err
	}
	var pois []ocmPOI
	if err := json.Unmarshal(raw, &pois); err != nil {
		return nil, err
	}
	pois = slices.DeleteFunc(pois, func(p ocmPOI) bool {
		a := p.AddressInfo
		return a.Latitude < b.South || a.Latitude > b.North || a.Longitude < b.West || a.Longitude > b.East
	})
	return fromOCM(pois), nil
}

func fromOCM(pois []ocmPOI) []Station {
	var out []Station
	for _, p := range pois {
		if p.StatusType != nil && p.StatusType.IsOperational != nil && !*p.StatusType.IsOperational {
			continue
		}
		a := p.AddressInfo
		s := Station{
			Key: fmt.Sprintf("ocm:%d", p.ID), Lat: a.Latitude, Lng: a.Longitude,
			Street: a.AddressLine1, City: a.Town, State: a.StateOrProvince,
			Instructions: a.AccessComments, Public: true, Price: ParsePrice(p.UsageCost),
		}
		if a.Country != nil {
			s.Country = a.Country.Title
		}
		if p.OperatorInfo != nil {
			s.Operator, s.Website, s.Phone = p.OperatorInfo.Title, p.OperatorInfo.WebsiteURL, p.OperatorInfo.PhonePrimaryContact
		}
		if p.UsageType != nil {
			s.Public = !strings.HasPrefix(p.UsageType.Title, "Private")
		}
		for _, c := range p.Connections {
			s.MaxPowerKW = max(s.MaxPowerKW, c.PowerKW)
			s.Stalls += max(c.Quantity, 1)
		}
		if p.NumberOfPoints > 0 {
			s.Stalls = p.NumberOfPoints
		}
		s.Name = firstOf(a.Title, s.Operator, "Charging Station")
		if s.Valid() && !strings.HasPrefix(s.Operator, "Tesla") {
			out = append(out, s)
		}
	}
	return out
}

type OSM struct{ URL string }

type osmElement struct {
	Type   string  `json:"type"`
	ID     int64   `json:"id"`
	Lat    float64 `json:"lat"`
	Lon    float64 `json:"lon"`
	Center *struct{ Lat, Lon float64 }
	Tags   map[string]string `json:"tags"`
}

func (o OSM) Fetch(ctx context.Context, b BBox) ([]Station, error) {
	query := fmt.Sprintf(`[out:json][timeout:60];nwr["amenity"="charging_station"](%f,%f,%f,%f);out center tags;`, b.South, b.West, b.North, b.East)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, o.URL, strings.NewReader(url.Values{"data": {query}}.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	var res struct {
		Elements []osmElement `json:"elements"`
	}
	if err := getJSON(req, &res); err != nil {
		return nil, err
	}
	return fromOSM(res.Elements), nil
}

var powerPattern = regexp.MustCompile(`(?i)(\d+(?:[.,]\d+)?)\s*(kW|W)?`)

func parsePower(text string) float64 {
	best := 0.0
	for _, m := range powerPattern.FindAllStringSubmatch(text, -1) {
		v, _ := strconv.ParseFloat(strings.Replace(m[1], ",", ".", 1), 64)
		if strings.EqualFold(m[2], "W") || m[2] == "" && v > 1000 {
			v /= 1000
		}
		best = max(best, v)
	}
	return best
}

func fromOSM(elements []osmElement) []Station {
	var out []Station
	for _, e := range elements {
		t := e.Tags
		if e.Center != nil {
			e.Lat, e.Lon = e.Center.Lat, e.Center.Lon
		}
		s := Station{
			Key: fmt.Sprintf("osm:%s/%d", e.Type, e.ID), Lat: e.Lat, Lng: e.Lon,
			Operator: firstOf(t["operator"], t["brand"], t["network"]),
			Street:   firstOf(t["addr:street"] + " " + t["addr:housenumber"]),
			City:     firstOf(t["addr:city"], t["addr:district"]), State: t["addr:province"], Country: t["addr:country"],
			Phone: firstOf(t["phone"], t["contact:phone"]), Website: firstOf(t["website"], t["contact:website"]),
			Public: t["access"] != "private" && t["access"] != "no", Price: ParsePrice(t["charge"]),
		}
		s.Stalls, _ = strconv.Atoi(t["capacity"])
		sockets := 0
		for k, v := range t {
			if strings.HasPrefix(k, "socket:") {
				if strings.Count(k, ":") == 1 {
					n, _ := strconv.Atoi(v)
					sockets += max(n, 1)
				} else if strings.HasSuffix(k, ":output") {
					s.MaxPowerKW = max(s.MaxPowerKW, parsePower(v))
				}
			}
		}
		s.MaxPowerKW = max(s.MaxPowerKW, parsePower(t["charging_station:output"]))
		if s.Stalls == 0 {
			s.Stalls = max(sockets, 1)
		}
		s.Name = firstOf(t["name"], s.Operator, "Charging Station")
		if s.Valid() && !strings.HasPrefix(s.Operator, "Tesla") {
			out = append(out, s)
		}
	}
	return out
}

type File struct{ Path string }

func (f File) Fetch(_ context.Context, b BBox) ([]Station, error) {
	raw, err := os.ReadFile(f.Path)
	if err != nil {
		return nil, err
	}
	var all, out []Station
	if err := json.Unmarshal(raw, &all); err != nil {
		return nil, err
	}
	for _, s := range all {
		if s.Valid() && s.Lat >= b.South && s.Lat <= b.North && s.Lng >= b.West && s.Lng <= b.East {
			out = append(out, s)
		}
	}
	return out, nil
}
