// Package srow2pc is Saints Row 2 (PC): its SAKE upload hook, which records
// each uploaded file in a table the game reads back (docs/services/web.md).
package srow2pc

import "github.com/dead-game-entrepreneurs/reopenedspy/internal/service/web/sake"

// GameID is the catalog ID of srow2pc.
const GameID = 2110

// FileRecord is upstream StorageService's Saints Row 2 upload record.
var FileRecord = sake.FileRecord{Table: "user_file_storage", NameField: "filename", NameValue: "MPStorage",
	IDField: "file_id"}
