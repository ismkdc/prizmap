package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func parseCoordinate(reply string) (float64, error) {
	fields := strings.Fields(reply)
	if len(fields) < 3 || fields[0] != "boolean" || fields[1] != "true" {
		return 0, errors.New("coordinate unavailable")
	}
	return strconv.ParseFloat(fields[len(fields)-1], 64)
}

func readCoordinate(ctx context.Context, name string) (float64, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "dbus-send", "--system", "--print-reply=literal", "--reply-timeout=3000",
		"--dest=com.tesla.CenterDisplay", "/LocalDataValue",
		"com.tesla.LocalDataValue.DataGetValueRequest", "string:"+name).Output()
	if err != nil {
		return 0, err
	}
	return parseCoordinate(string(out))
}

const carFile = "charge_car.json"

func readCarFile(dir string, now time.Time) (lat, lng float64, ok bool) {
	path := filepath.Join(dir, carFile)
	info, err := os.Stat(path)
	if err != nil || now.Sub(info.ModTime()) > 10*time.Minute {
		return 0, 0, false
	}
	text, err := os.ReadFile(path)
	if err != nil {
		return 0, 0, false
	}
	var at []float64
	if json.Unmarshal(text, &at) != nil || len(at) != 2 {
		return 0, 0, false
	}
	lat, lng = at[0], at[1]
	return lat, lng, Station{Key: "vehicle", Lat: lat, Lng: lng}.Valid()
}

func VehicleLocation(ctx context.Context, dir string) (lat, lng float64, err error) {
	if lat, lng, ok := readCarFile(dir, time.Now()); ok {
		return lat, lng, nil
	}
	if lat, err = readCoordinate(ctx, "LOC_estimatedLat"); err != nil {
		return 0, 0, err
	}
	if lng, err = readCoordinate(ctx, "LOC_estimatedLon"); err != nil {
		return 0, 0, err
	}
	if (Station{Key: "vehicle", Lat: lat, Lng: lng}).Valid() {
		return lat, lng, nil
	}
	return 0, 0, errors.New("invalid vehicle location")
}
