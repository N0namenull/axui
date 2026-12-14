// Package geoip maps IP addresses to countries for routing rules and connection flags.
//
// Several MMDB country databases may be configured; Set answers lookups in
// priority order. Built-in sources are listed in Builtins, and Store keeps
// downloaded copies fresh. Any MMDB with country.iso_code is supported.
package geoip

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/oschwald/maxminddb-golang/v2"
)

// record decodes only the country ISO field needed from an MMDB result.
type record struct {
	Country struct {
		ISOCode string `maxminddb:"iso_code"`
	} `maxminddb:"country"`
}

// DB wraps an open country MMDB and exposes its build metadata.
type DB struct {
	r     *maxminddb.Reader
	Built time.Time
	Type  string

	treeChecked atomic.Bool
}

// Open maps a country database; callers must close it when no longer needed.
func Open(path string) (*DB, error) {
	r, err := maxminddb.Open(path)
	if err != nil {
		return nil, err
	}
	return &DB{r: r, Built: time.Unix(int64(r.Metadata.BuildEpoch), 0), Type: r.Metadata.DatabaseType}, nil
}

// Close releases the underlying MMDB reader.
func (db *DB) Close() error { return db.r.Close() }

// Country returns the uppercase ISO country code, or an empty string.
func (db *DB) Country(ip netip.Addr) string {
	var rec record
	if err := db.r.Lookup(ip.Unmap()).Decode(&rec); err != nil {
		return ""
	}
	return strings.ToUpper(rec.Country.ISOCode)
}

var ErrInvalidTree = errors.New("IP database search tree is invalid")
var ErrTooManyNetworks error = treeValidationError{msg: "IP database search tree holds more networks than its node count allows"}
var ErrDatabaseTooLarge error = treeValidationError{msg: "IP database exceeds the supported network or prefix count"}

type treeValidationError struct{ msg string }

func (e treeValidationError) Error() string { return e.msg }
func (e treeValidationError) Unwrap() error { return ErrInvalidTree }

var (
	maxTreeNodes  uint   = 3_000_000
	maxTreeLeaves uint64 = 8_000_000
	maxPrefixes          = 2_000_000
)

type prefixBudget int

func (b *prefixBudget) take(n int) error {
	*b += prefixBudget(n)
	if int(*b) > maxPrefixes {
		return ErrDatabaseTooLarge
	}
	return nil
}

// CheckTree counts empty leaves and aliases before decoding any records.
// IPv4 aliases can visit a subtree four times; shared children can otherwise
// expand exponentially. Only successful checks of immutable files are cached.
func (db *DB) CheckTree(ctx context.Context) error {
	if err := context.Cause(ctx); err != nil {
		return err
	}
	if db.treeChecked.Load() {
		return nil
	}
	if db.r.Metadata.NodeCount > maxTreeNodes {
		return ErrDatabaseTooLarge
	}
	limit := 4 * (uint64(db.r.Metadata.NodeCount) + 1)
	var n uint64
	for res := range db.r.Networks(maxminddb.IncludeAliasedNetworks(), maxminddb.IncludeNetworksWithoutData()) {
		if err := context.Cause(ctx); err != nil {
			return err
		}
		if err := res.Err(); err != nil {
			return fmt.Errorf("%w: %w", ErrInvalidTree, err)
		}
		n++
		if n > limit {
			return ErrTooManyNetworks
		}
		if n > maxTreeLeaves {
			return ErrDatabaseTooLarge
		}
	}
	if err := context.Cause(ctx); err != nil {
		return err
	}
	db.treeChecked.Store(true)
	return nil
}

func (db *DB) networks(want map[string]bool, fn func(p netip.Prefix, cc string), known func(netip.Prefix)) error {
	if err := db.CheckTree(context.Background()); err != nil {
		return err
	}
	var collected prefixBudget
	for res := range db.r.Networks() {
		var rec record
		if err := res.Decode(&rec); err != nil {
			return err
		}
		cc := strings.ToUpper(rec.Country.ISOCode)
		if cc == "" {
			continue
		}
		if known != nil {
			known(res.Prefix())
		}
		if !want[cc] {
			continue
		}
		if err := collected.take(1); err != nil {
			return err
		}
		fn(res.Prefix(), cc)
	}
	return nil
}

// Prefixes collects the requested countries' subnets in one database traversal.
func (db *DB) Prefixes(codes []string) (map[string][]netip.Prefix, error) {
	want := wanted(codes)
	out := map[string][]netip.Prefix{}
	err := db.networks(want, func(p netip.Prefix, cc string) {
		out[cc] = append(out[cc], p)
	}, nil)
	if err != nil {
		return nil, err
	}
	for cc := range out {
		sort.Slice(out[cc], func(i, j int) bool { return out[cc][i].Addr().Less(out[cc][j].Addr()) })
	}
	return out, nil
}

// PrefixesBounded collects selected countries' subnets, rejecting selections
// with no matches or more than maxPrefixes total results.
func (db *DB) PrefixesBounded(codes []string, maxPrefixes int) (map[string][]netip.Prefix, error) {
	if len(codes) == 0 || maxPrefixes < 1 {
		return nil, errors.New("empty or invalid GeoIP selection")
	}
	want := wanted(codes)
	if len(want) == 0 {
		return nil, errors.New("empty GeoIP selection")
	}
	if err := db.CheckTree(context.Background()); err != nil {
		return nil, err
	}
	out := make(map[string][]netip.Prefix, len(want))
	total := 0
	for res := range db.r.Networks() {
		var rec record
		if err := res.Decode(&rec); err != nil {
			return nil, err
		}
		cc := strings.ToUpper(rec.Country.ISOCode)
		if !want[cc] {
			continue
		}
		if total == maxPrefixes {
			return nil, errors.New("GeoIP selection exceeds prefix limit")
		}
		total++
		out[cc] = append(out[cc], res.Prefix())
	}
	for code := range want {
		if len(out[code]) == 0 {
			return nil, fmt.Errorf("GeoIP selection %q is missing or empty", code)
		}
		sort.Slice(out[code], func(i, j int) bool { return out[code][i].Addr().Less(out[code][j].Addr()) })
	}
	return out, nil
}

// hasCountries reports whether any of the first networks carries country.iso_code,
// rejecting MMDBs such as ASN databases that would match no country.
func (db *DB) hasCountries(ctx context.Context) (bool, error) {
	if err := context.Cause(ctx); err != nil {
		return false, err
	}
	n := 0
	for res := range db.r.Networks(maxminddb.IncludeNetworksWithoutData()) {
		if err := context.Cause(ctx); err != nil {
			return false, err
		}
		if !res.Found() {
			continue
		}
		var rec record
		if res.Decode(&rec) == nil && rec.Country.ISOCode != "" {
			return true, nil
		}
		if n++; n > 100_000 {
			break
		}
	}
	return false, context.Cause(ctx)
}

func wanted(codes []string) map[string]bool {
	want := map[string]bool{}
	for _, c := range codes {
		want[strings.ToUpper(c)] = true
	}
	return want
}

// Flag converts an ISO country code to a flag emoji (RU → 🇷🇺).
func Flag(cc string) string {
	if len(cc) != 2 {
		return ""
	}
	cc = strings.ToUpper(cc)
	return string(rune(0x1F1E6+int(cc[0]-'A'))) + string(rune(0x1F1E6+int(cc[1]-'A')))
}
