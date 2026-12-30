package main

import (
	"cmp"
	"math"
	"slices"
	"strings"
)

const sameSiteMeters = 60

func distance(a, b Station) float64 {
	x := (a.Lng - b.Lng) * math.Cos((a.Lat+b.Lat)/2*math.Pi/180)
	return 111320 * math.Hypot(x, a.Lat-b.Lat)
}

func cell(s Station, dx, dy int) [2]int {
	return [2]int{int(math.Floor(s.Lat*500)) + dx, int(math.Floor(s.Lng*500)) + dy}
}

func Merge(groups ...[]Station) []Station {
	var out []Station
	grid := map[[2]int][]int{}
	for _, group := range groups {
		known := len(out)
		for _, s := range group {
			if s = s.Clean(); !s.Valid() {
				continue
			}
			match := -1
			for dx := -1; dx <= 1; dx++ {
				for dy := -1; dy <= 1; dy++ {
					for _, i := range grid[cell(s, dx, dy)] {
						if i < known && distance(out[i], s) < sameSiteMeters {
							match = i
						}
					}
				}
			}
			if match < 0 {
				grid[cell(s, 0, 0)] = append(grid[cell(s, 0, 0)], len(out))
				out = append(out, s)
				continue
			}
			kept := &out[match]
			kept.Operator = firstOf(kept.Operator, s.Operator)
			kept.Phone = firstOf(kept.Phone, s.Phone)
			kept.Website = firstOf(kept.Website, s.Website)
			kept.Street = firstOf(kept.Street, s.Street)
			kept.City = firstOf(kept.City, s.City)
			kept.Country = firstOf(kept.Country, s.Country)
			kept.MaxPowerKW = max(kept.MaxPowerKW, s.MaxPowerKW)
			if kept.Price == nil {
				kept.Price = s.Price
			}
		}
	}
	return out
}

func Nearest(stations []Station, center Station, limit int) []Station {
	if limit <= 0 || len(stations) <= limit {
		return stations
	}
	slices.SortStableFunc(stations, func(a, b Station) int {
		return cmp.Compare(distance(a, center), distance(b, center))
	})
	return stations[:limit]
}

func PrioritizeFastLive(stations []Station, center Station, slowLimit int) {
	var slow []int
	for i, s := range stations {
		if s.Live && !s.Tracked && s.PowerType() != "DC" {
			slow = append(slow, i)
		}
	}
	slices.SortStableFunc(slow, func(a, b int) int {
		return cmp.Compare(distance(stations[a], center), distance(stations[b], center))
	})
	for n, i := range slow {
		if n >= slowLimit {
			stations[i].Live = false
		}
	}
}

func FilterOperators(stations []Station, show, hide []string) []Station {
	matches := func(s Station, names []string) bool {
		return slices.ContainsFunc(names, func(name string) bool {
			return strings.HasPrefix(foldOperator(s.Operator), foldOperator(name))
		})
	}
	return slices.DeleteFunc(stations, func(s Station) bool {
		return len(show) > 0 && !matches(s, show) || matches(s, hide)
	})
}

var operatorFold = strings.NewReplacer("ş", "s", "ı", "i", "i̇", "i", "ç", "c", "ğ", "g", "ö", "o", "ü", "u")

func foldOperator(name string) string {
	return operatorFold.Replace(strings.ToLower(strings.TrimSpace(name)))
}
