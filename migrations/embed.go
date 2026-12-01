package migrations

import _ "embed"

//go:embed sqlite/001_init.sql
var SQLiteInitSQL string
