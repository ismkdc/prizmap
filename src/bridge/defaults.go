package main

func defaults() Config {
	return Config{
		DataDir: "/home/tesla/.Tesla/data", CacheDir: "/home/tesla/.Tesla/data/charge-bridge",
		Lat: 41.0422, Lng: 29.0083, RadiusKM: 1200, FollowCar: true,
		PollSeconds: 30, StaticHours: 24, MaxStations: 15000, MemoryMB: 64,
		LogosFile: "logos.json",
		EPDK: &EPDK{
			URL: "https://sarjtr.epdk.gov.tr/sarjet/api", UserAgent: "Dart/3.5 (dart:io)",
			Details: 50, PerFetch: 10, Learn: 5,
			SeedFile: "epdk_seed.json", ListFile: "epdk_list.json", MovesFile: "epdk_moves.json", FixedList: true,
			Area: &BBox{South: 35.8, West: 25.6, North: 42.2, East: 44.9},
		},
	}
}
