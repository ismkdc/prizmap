package main

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
)

type OCPI struct {
	URL   string
	Token string
}

type ocpiOwner struct {
	CountryCode string `json:"country_code"`
	PartyID     string `json:"party_id"`
}

type ocpiLocation struct {
	ocpiOwner
	ID          string `json:"id"`
	Publish     *bool  `json:"publish"`
	Name        string `json:"name"`
	Address     string `json:"address"`
	City        string `json:"city"`
	State       string `json:"state"`
	Country     string `json:"country"`
	Coordinates struct {
		Latitude  string `json:"latitude"`
		Longitude string `json:"longitude"`
	} `json:"coordinates"`
	Operator *struct {
		Name    string `json:"name"`
		Website string `json:"website"`
	} `json:"operator"`
	EVSEs []struct {
		Status     string `json:"status"`
		Connectors []struct {
			PowerType        string   `json:"power_type"`
			MaxElectricPower float64  `json:"max_electric_power"`
			TariffIDs        []string `json:"tariff_ids"`
		} `json:"connectors"`
	} `json:"evses"`
}

type ocpiTariff struct {
	ocpiOwner
	ID       string `json:"id"`
	Currency string `json:"currency"`
	Elements []struct {
		PriceComponents []struct {
			Type  string  `json:"type"`
			Price float64 `json:"price"`
			VAT   float64 `json:"vat"`
		} `json:"price_components"`
	} `json:"elements"`
}

func ocpiPages[T any](ctx context.Context, o OCPI, module string) ([]T, error) {
	const limit = 100
	var all []T
	for offset := 0; ; {
		u := fmt.Sprintf("%s/%s?offset=%d&limit=%d", strings.TrimRight(o.URL, "/"), module, offset, limit)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Token "+o.Token)
		var page struct {
			Data       []T    `json:"data"`
			StatusCode int    `json:"status_code"`
			Message    string `json:"status_message"`
		}
		if err := getJSON(req, &page); err != nil {
			return nil, err
		}
		if page.StatusCode >= 2000 {
			return nil, fmt.Errorf("ocpi %s: %d %s", module, page.StatusCode, page.Message)
		}
		if len(page.Data) == 0 {
			return all, nil
		}
		all = append(all, page.Data...)
		offset += len(page.Data)
	}
}

func (o OCPI) Fetch(ctx context.Context, b BBox) ([]Station, error) {
	locations, err := ocpiPages[ocpiLocation](ctx, o, "locations")
	if err != nil {
		return nil, err
	}
	tariffs, err := ocpiPages[ocpiTariff](ctx, o, "tariffs")
	if err != nil {
		tariffs = nil
	}
	var out []Station
	for _, s := range fromOCPI(o.URL, locations, tariffs) {
		if s.Lat >= b.South && s.Lat <= b.North && s.Lng >= b.West && s.Lng <= b.East {
			out = append(out, s)
		}
	}
	return out, nil
}

func fromOCPI(origin string, locations []ocpiLocation, tariffs []ocpiTariff) []Station {
	type tariffKey struct {
		ocpiOwner
		id string
	}
	prices := map[tariffKey]*Price{}
	for _, t := range tariffs {
		var price *Price
		idle := 0.0
		for _, e := range t.Elements {
			for _, c := range e.PriceComponents {
				gross := c.Price * (1 + c.VAT/100)
				switch {
				case c.Type == "ENERGY" && price == nil:
					price = &Price{Currency: t.Currency, PerKWh: gross}
				case c.Type == "PARKING_TIME":
					idle = max(idle, gross/60)
				}
			}
		}
		if price != nil {
			price.IdlePerMinute = idle
			prices[tariffKey{t.ocpiOwner, t.ID}] = price
		}
	}
	var out []Station
	for _, l := range locations {
		if l.Publish != nil && !*l.Publish {
			continue
		}
		s := Station{
			Key: "ocpi:" + origin + "/" + l.ID, Street: l.Address, City: l.City, State: l.State, Country: l.Country,
			Public: true, Live: true,
		}
		s.Lat, _ = strconv.ParseFloat(l.Coordinates.Latitude, 64)
		s.Lng, _ = strconv.ParseFloat(l.Coordinates.Longitude, 64)
		if l.Operator != nil {
			s.Operator, s.Website = l.Operator.Name, l.Operator.Website
		}
		s.Name = firstOf(l.Name, s.Operator, "Charging Station")
		for _, e := range l.EVSEs {
			if e.Status == "REMOVED" || e.Status == "PLANNED" {
				continue
			}
			s.Stalls++
			group := &s.AC
			for _, c := range e.Connectors {
				if c.PowerType == "DC" {
					group = &s.DC
				}
				s.MaxPowerKW = max(s.MaxPowerKW, c.MaxElectricPower/1000)
				for _, id := range c.TariffIDs {
					if s.Price == nil {
						s.Price = prices[tariffKey{l.ocpiOwner, id}]
					}
				}
			}
			switch e.Status {
			case "AVAILABLE":
				group.Available++
			case "CHARGING", "BLOCKED", "RESERVED":
				group.Occupied++
			case "INOPERATIVE", "OUTOFORDER":
				group.Down++
			default:
				group.Unknown++
			}
		}
		if s.Valid() && s.Stalls > 0 {
			out = append(out, s)
		}
	}
	return out
}
