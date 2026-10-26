// Package dal4bookius provides dalgo key and entry helpers for Bookius
// extension-owned collections.
package dal4bookius

import (
	"github.com/dal-go/record"
	"github.com/sneat-co/bookius/backend/const4bookius"
	"github.com/sneat-co/bookius/backend/models4bookius"
)

// VendorBotEntry is a vendor bot record with its Code (string key) and dalgo key.
type VendorBotEntry = record.DataWithID[string, *models4bookius.VendorBotDbo]

// NewVendorBotKey locates global bootstrap routing metadata by Telegram code.
func NewVendorBotKey(code string) *record.Key {
	return record.NewKeyWithParentAndID(VendorBotRootKey(), const4bookius.VendorBotsCollection, code)
}

// NewVendorBotEntry builds an empty vendor bot entry for the given code.
func NewVendorBotEntry(code string) (entry VendorBotEntry) {
	key := NewVendorBotKey(code)
	entry.ID = code
	entry.FullID = code
	entry.Key = key
	entry.Data = new(models4bookius.VendorBotDbo)
	entry.Record = record.NewRecordWithData(key, entry.Data)
	return
}

// VendorBotRootKey owns the private global bot-routing registry. A bot may be
// registered before it is linked to a business space.
func VendorBotRootKey() *record.Key { return record.NewKeyWithID("ext", const4bookius.ExtensionID) }
