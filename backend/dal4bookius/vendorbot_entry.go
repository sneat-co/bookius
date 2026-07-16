// Package dal4bookius provides dalgo key and entry helpers for Bookius
// top-level collections.
package dal4bookius

import (
	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/dalgo/record"
	"github.com/sneat-co/bookius/backend/const4bookius"
	"github.com/sneat-co/bookius/backend/models4bookius"
)

// VendorBotEntry is a vendor bot record with its Code (string key) and dalgo key.
type VendorBotEntry = record.DataWithID[string, *models4bookius.VendorBotDbo]

// NewVendorBotKey builds the top-level key bookiusVendorBots/{code}.
func NewVendorBotKey(code string) *dal.Key {
	return dal.NewKeyWithID(const4bookius.VendorBotsCollection, code)
}

// NewVendorBotEntry builds an empty vendor bot entry for the given code.
func NewVendorBotEntry(code string) (entry VendorBotEntry) {
	key := NewVendorBotKey(code)
	entry.ID = code
	entry.FullID = code
	entry.Key = key
	entry.Data = new(models4bookius.VendorBotDbo)
	entry.Record = dal.NewRecordWithData(key, entry.Data)
	return
}
