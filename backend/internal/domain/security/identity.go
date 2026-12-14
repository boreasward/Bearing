// Package security is the multi-market (US / CN / HK) security identity, the exchange calendars, the backfill window
// and the corporate-action price adjustment of the market data foundation. It is pure: it reads neither the clock nor
// any file, and imports only the standard library and decimal.
package security

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"
	_ "time/tzdata" // the exchange days must not depend on the machine's zone files
)

// Markets and asset types of a security_id.
const (
	MarketUS = "US"
	MarketCN = "CN"
	MarketHK = "HK"

	AssetStock = "stock"
	AssetIndex = "index"
)

// Vendors a symbol can be mapped to.
const (
	VendorYFinance  = "yfinance"
	VendorTiingo    = "tiingo"
	VendorEastmoney = "eastmoney"
	VendorTencent   = "tencent"
	VendorCSIndex   = "csindex"
)

var (
	// ErrInvalidID marks a security_id that is malformed, of an unknown market, or not in its canonical shape.
	ErrInvalidID = errors.New("invalid security id")
	// ErrUnsupportedAsset marks an asset type the foundation does not carry (etf included).
	ErrUnsupportedAsset = errors.New("unsupported asset type")
)

var (
	usStockCode = regexp.MustCompile(`^[A-Z][A-Z0-9]{0,9}(?:-[A-Z])?$`)
	indexCode   = regexp.MustCompile(`^[A-Z][A-Z0-9]{0,15}$`)
	cnCode      = regexp.MustCompile(`^[0-9]{6}\.(?:SH|SZ|BJ)$`)
	hkStockCode = regexp.MustCompile(`^([0-9]{1,5})\.HK$`)
)

// ID is the unified security identity <MARKET>:<ASSET_TYPE>:<CODE>.
type ID struct {
	Market, AssetType, Code string
}

// String is the canonical security_id.
func (id ID) String() string { return id.Market + ":" + id.AssetType + ":" + id.Code }

// ParseID reads and normalizes a security_id: BRK.B becomes BRK-B, Shanghai/Shenzhen/Beijing codes need their
// suffix, Hong Kong stock codes are padded to five digits. Bare A-share codes, unknown markets and etf are refused.
func ParseID(s string) (ID, error) {
	parts := strings.Split(strings.TrimSpace(s), ":")
	if len(parts) != 3 {
		return ID{}, fmt.Errorf("%w: %q is not MARKET:asset_type:CODE", ErrInvalidID, s)
	}
	market := strings.ToUpper(strings.TrimSpace(parts[0]))
	assetType := strings.ToLower(strings.TrimSpace(parts[1]))
	code := strings.ToUpper(strings.TrimSpace(parts[2]))
	switch market {
	case MarketUS, MarketCN, MarketHK:
	default:
		return ID{}, fmt.Errorf("%w: unknown market in %q", ErrInvalidID, s)
	}
	switch assetType {
	case AssetStock, AssetIndex:
	default:
		return ID{}, fmt.Errorf("%w: %q in %q (only stock and index)", ErrUnsupportedAsset, assetType, s)
	}
	normalized, ok := normalizeCode(market, assetType, code)
	if !ok {
		return ID{}, fmt.Errorf("%w: code of %q", ErrInvalidID, s)
	}
	return ID{market, assetType, normalized}, nil
}

func normalizeCode(market, assetType, code string) (string, bool) {
	switch {
	case market == MarketUS && assetType == AssetStock:
		code = strings.ReplaceAll(code, ".", "-")
		return code, usStockCode.MatchString(code)
	case market == MarketCN:
		return code, cnCode.MatchString(code)
	case market == MarketHK && assetType == AssetStock:
		m := hkStockCode.FindStringSubmatch(code)
		if m == nil || strings.Trim(m[1], "0") == "" {
			return "", false
		}
		return strings.Repeat("0", 5-len(m[1])) + m[1] + ".HK", true
	default: // US and HK indices
		return code, indexCode.MatchString(code)
	}
}

var (
	locations = map[string]string{MarketUS: "America/New_York", MarketCN: "Asia/Shanghai", MarketHK: "Asia/Hong_Kong"}
	currency  = map[string]string{MarketUS: "USD", MarketCN: "CNY", MarketHK: "HKD"}
)

// Location is the exchange zone of a market, in which trade dates are local calendar dates.
func Location(market string) (*time.Location, bool) {
	name, ok := locations[market]
	if !ok {
		return nil, false
	}
	return loadLocation(name)
}

// VendorSymbol maps a security to a vendor's symbol. An explicit entry (md_securities.vendor_symbols) wins; an
// explicit empty string means the vendor does not carry the security. Without one the deterministic rules of design
// §5.1 apply; where there is none (US stock on the Chinese sources, every US and HK index except Tencent's HK
// form) the answer is false rather than a guess.
func VendorSymbol(id ID, vendor string, explicit map[string]string) (string, bool) {
	if symbol, found := explicit[vendor]; found {
		return symbol, symbol != ""
	}
	if !knownVendor(vendor) {
		return "", false
	}
	switch id.Market {
	case MarketUS:
		if id.AssetType == AssetStock && (vendor == VendorYFinance || vendor == VendorTiingo) {
			return id.Code, true
		}
	case MarketCN:
		return cnSymbol(id, vendor)
	case MarketHK:
		return hkSymbol(id, vendor)
	}
	return "", false
}

func cnSymbol(id ID, vendor string) (string, bool) {
	digits, exchange, found := strings.Cut(id.Code, ".")
	if !found {
		return "", false
	}
	switch vendor {
	case VendorYFinance:
		switch exchange {
		case "SH":
			return digits + ".SS", true
		case "SZ":
			return digits + ".SZ", true
		}
	case VendorTiingo: // only the Shanghai/Shenzhen stock candidates; whether they are enabled is for the caller
		if id.AssetType == AssetStock && (exchange == "SH" || exchange == "SZ") {
			return digits, true
		}
	case VendorEastmoney:
		if exchange == "SH" {
			return "1." + digits, true
		}
		return "0." + digits, true
	case VendorTencent:
		return strings.ToLower(exchange) + digits, true
	case VendorCSIndex:
		if id.AssetType == AssetIndex && exchange == "SH" {
			return digits, true
		}
	}
	return "", false
}

func hkSymbol(id ID, vendor string) (string, bool) {
	if id.AssetType == AssetIndex {
		if vendor == VendorTencent {
			return "hk" + id.Code, true
		}
		return "", false
	}
	digits := strings.TrimSuffix(id.Code, ".HK")
	switch vendor {
	case VendorYFinance:
		return strings.TrimPrefix(digits, "0") + ".HK", true
	case VendorEastmoney:
		return "116." + digits, true
	case VendorTencent:
		return "hk" + digits, true
	}
	return "", false
}

// IndexSeed is one entry of config/universes/core_indices.json.
type IndexSeed struct {
	ID            ID
	NameZH        string
	NameEN        string
	Currency      string
	VendorSymbols map[string]string
}

type coreIndicesFile struct {
	Name    string `json:"name"`
	AsOf    string `json:"as_of"`
	Source  string `json:"source"`
	Note    string `json:"note"`
	Indices []struct {
		SecurityID    string            `json:"security_id"`
		NameZH        string            `json:"name_zh"`
		NameEN        string            `json:"name_en"`
		Currency      string            `json:"currency"`
		VendorSymbols map[string]string `json:"vendor_symbols"`
	} `json:"indices"`
}

// ParseCoreIndicesJSON reads and checks the core index seed list: canonical index ids, no duplicates, names, the
// currency of the market, and non-empty symbols of known vendors only.
func ParseCoreIndicesJSON(data []byte) ([]IndexSeed, error) {
	var file coreIndicesFile
	if err := decodeStrict(data, &file); err != nil {
		return nil, fmt.Errorf("core indices: %w", err)
	}
	if len(file.Indices) == 0 {
		return nil, errors.New("core indices: no indices")
	}
	seeds := make([]IndexSeed, 0, len(file.Indices))
	seen := map[string]bool{}
	for _, entry := range file.Indices {
		id, err := ParseID(entry.SecurityID)
		if err != nil {
			return nil, fmt.Errorf("core indices: %w", err)
		}
		switch {
		case id.String() != entry.SecurityID:
			return nil, fmt.Errorf("core indices: %q is not canonical (%s)", entry.SecurityID, id)
		case id.AssetType != AssetIndex:
			return nil, fmt.Errorf("core indices: %s is not an index", id)
		case seen[entry.SecurityID]:
			return nil, fmt.Errorf("core indices: duplicate %s", id)
		case entry.NameZH == "" || entry.NameEN == "":
			return nil, fmt.Errorf("core indices: %s needs both names", id)
		case entry.Currency != currency[id.Market]:
			return nil, fmt.Errorf("core indices: %s currency %q, want %s", id, entry.Currency, currency[id.Market])
		}
		seen[entry.SecurityID] = true
		for vendor, symbol := range entry.VendorSymbols {
			if !knownVendor(vendor) {
				return nil, fmt.Errorf("core indices: %s has unknown vendor %q", id, vendor)
			}
			if symbol == "" {
				return nil, fmt.Errorf("core indices: %s has an empty %s symbol", id, vendor)
			}
		}
		seeds = append(seeds, IndexSeed{id, entry.NameZH, entry.NameEN, entry.Currency, entry.VendorSymbols})
	}
	return seeds, nil
}

func knownVendor(vendor string) bool {
	switch vendor {
	case VendorYFinance, VendorTiingo, VendorEastmoney, VendorTencent, VendorCSIndex:
		return true
	}
	return false
}

// decodeStrict is json.Unmarshal that refuses unknown fields and trailing data.
func decodeStrict(data []byte, into any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(into); err != nil {
		return err
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return errors.New("trailing data after the JSON document")
	}
	return nil
}
