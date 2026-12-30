package main

import (
	"encoding/base64"
	"encoding/binary"
	"time"
)

const usabilityType = "type.googleapis.com/tesla.proto.usability.v1.ThirdPartyChargingSiteUsability"

func appendUint(b []byte, field int, v uint64) []byte {
	if v == 0 {
		return b
	}
	return binary.AppendUvarint(binary.AppendUvarint(b, uint64(field<<3)), v)
}

func appendBytes(b []byte, field int, v []byte) []byte {
	b = binary.AppendUvarint(b, uint64(field<<3|2))
	return append(binary.AppendUvarint(b, uint64(len(v))), v...)
}

func (c Counts) encode() []byte {
	b := appendUint(nil, 1, uint64(c.Available))
	b = appendUint(b, 2, uint64(c.Occupied))
	b = appendUint(b, 3, uint64(c.Down))
	return appendUint(b, 4, uint64(c.Unknown))
}

func EncodeUsability(s Station, at time.Time) string {
	all := Counts{
		s.AC.Available + s.DC.Available, s.AC.Occupied + s.DC.Occupied,
		s.AC.Down + s.DC.Down, s.AC.Unknown + s.DC.Unknown,
	}
	m := appendBytes(nil, 1, all.encode())
	m = appendBytes(m, 2, s.AC.encode())
	m = appendBytes(m, 3, s.DC.encode())
	m = appendBytes(m, 5, appendUint(nil, 1, uint64(at.Unix())))
	m = appendBytes(m, 6, appendBytes(nil, 1, []byte(s.GUID())))
	wrapped := appendBytes(nil, 1, []byte(usabilityType))
	wrapped = appendBytes(wrapped, 2, m)
	return base64.StdEncoding.EncodeToString(wrapped)
}
