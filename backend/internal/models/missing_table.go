package models

import "regexp"

// SettingsTable is the table of the Setting model.
const SettingsTable = "settings"

// missingTablePattern finds the table name in SQLite's "no such table" error.
var missingTablePattern = regexp.MustCompile(`no such table: (\w+)`)

// IsMissingTable reports whether err is SQLite's "no such table" error for exactly this table. Readers use it to treat
// a table that does not exist yet as one without rows. Any other error, and a missing other table, is a failed read.
//
// Do not replace it with Migrator().HasTable: that call drops its own read error, so on a database that cannot be read
// it answers "no table" and the failed read looks like an empty one.
func IsMissingTable(err error, table string) bool {
	if err == nil {
		return false
	}
	match := missingTablePattern.FindStringSubmatch(err.Error())
	return len(match) == 2 && match[1] == table
}
