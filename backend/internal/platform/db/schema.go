package db

import "gorm.io/gorm"

// workbenchTables are what every read and write of the workbench needs (core/schema.py).
var workbenchTables = []string{"price_bars", "news_items", "news_item_tickers", "filings", "earnings_dates",
	"watchlist_items", "macro_observations"}

// MissingWorkbenchTables is core.schema.missing_tables of the workbench: the tables, and the filings.accepted_at
// column, an unmigrated database still lacks. Read only.
func MissingWorkbenchTables(conn *gorm.DB) ([]string, error) {
	var missing []string
	for _, table := range workbenchTables {
		var found bool
		if err := conn.Raw("SELECT to_regclass(?) IS NOT NULL", table).Row().Scan(&found); err != nil {
			return nil, err
		}
		if !found {
			missing = append(missing, table)
			continue
		}
		if table != "filings" {
			continue
		}
		err := conn.Raw("SELECT EXISTS (SELECT 1 FROM information_schema.columns WHERE table_name = 'filings' " +
			"AND column_name = 'accepted_at' AND table_schema = ANY(current_schemas(false)))").Row().Scan(&found)
		if err != nil {
			return nil, err
		}
		if !found {
			missing = append(missing, "filings.accepted_at")
		}
	}
	return missing, nil
}
