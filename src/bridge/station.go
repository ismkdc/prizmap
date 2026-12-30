package main

import (
	"crypto/sha1"
	"fmt"
	"hash/fnv"
	"math"
	"strings"
	"unicode"
)

type Counts struct {
	Available, Occupied, Down, Unknown uint32
}

func (c Counts) Total() uint32 {
	return c.Available + c.Occupied + c.Down + c.Unknown
}

type Price struct {
	Currency      string
	PerKWh        float64
	IdlePerMinute float64
}

type Station struct {
	Key          string
	Name         string
	Operator     string
	Lat, Lng     float64
	Street       string
	City         string
	State        string
	Country      string
	Phone        string
	Website      string
	Instructions string
	Public       bool
	MaxPowerKW   float64
	Stalls       int
	Price        *Price
	Live         bool
	Tracked      bool
	Current      string
	AC, DC       Counts
}

const guidPrefix = "c4a26e00-"

func (s Station) GUID() string {
	h := sha1.Sum([]byte("charge-bridge/" + s.Key))
	b := h[:16]
	b[6] = b[6]&0x0f | 0x50
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%s%x-%x-%x-%x", guidPrefix, b[4:6], b[6:8], b[8:10], b[10:16])
}

func (s Station) SiteID() int32 {
	h := fnv.New32a()
	h.Write([]byte(s.Key))
	return int32(1<<30 | h.Sum32()&(1<<30-1))
}

func (s Station) KnownStatus() bool {
	return s.AC.Total()+s.DC.Total() > s.AC.Unknown+s.DC.Unknown
}

func (s Station) PowerType() string {
	if s.MaxPowerKW > 43 || s.DC.Total() > 0 {
		return "DC"
	}
	if s.MaxPowerKW == 0 && s.AC.Total() == 0 {
		return s.Current
	}
	return "AC"
}

func (s Station) Valid() bool {
	return s.Key != "" && !(s.Lat == 0 && s.Lng == 0) && math.Abs(s.Lat) <= 90 && math.Abs(s.Lng) <= 180
}

func cleanText(text string, limit int) string {
	text = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == unicode.ReplacementChar {
			return ' '
		}
		return r
	}, text)
	text = strings.Join(strings.Fields(text), " ")
	if runes := []rune(text); len(runes) > limit {
		text = string(runes[:limit])
	}
	return text
}

func (s Station) Clean() Station {
	for _, field := range []*string{&s.Name, &s.Operator, &s.Street, &s.City, &s.State, &s.Country, &s.Phone} {
		*field = cleanText(*field, 120)
	}
	s.Website, s.Instructions = cleanText(s.Website, 300), cleanText(s.Instructions, 500)
	if !(s.MaxPowerKW >= 0 && s.MaxPowerKW <= 2000) {
		s.MaxPowerKW = 0
	}
	s.Stalls = min(max(s.Stalls, 0), 1000)
	if s.Price != nil && !(s.Price.PerKWh > 0 && s.Price.PerKWh < 1000) {
		s.Price = nil
	}
	return s
}

type BBox struct {
	South, West, North, East float64
}

func (b BBox) Reaches(area *BBox) bool {
	return area == nil || b.South <= area.North && b.North >= area.South && b.West <= area.East && b.East >= area.West
}

func (b BBox) Center() (lat, lng float64) {
	return (b.South + b.North) / 2, (b.West + b.East) / 2
}

func (b BBox) Within(radiusKM float64) BBox {
	lat, lng := b.Center()
	near := Around(lat, lng, radiusKM)
	return BBox{max(b.South, near.South), max(b.West, near.West), min(b.North, near.North), min(b.East, near.East)}
}

func Around(lat, lng, radiusKM float64) BBox {
	dLat := radiusKM / 111.32
	dLng := radiusKM / (111.32 * math.Max(math.Cos(lat*math.Pi/180), 0.01))
	return BBox{
		math.Max(lat-dLat, -90), math.Max(lng-dLng, -180),
		math.Min(lat+dLat, 90), math.Min(lng+dLng, 180),
	}
}
