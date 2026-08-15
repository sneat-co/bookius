package dal4bookius

import (
	"github.com/dal-go/record"
	"github.com/sneat-co/bookius/backend/const4bookius"
	"github.com/sneat-co/bookius/backend/models4bookius"
)

type CompetitionEntryTargetEntry = record.DataWithID[string, *models4bookius.CompetitionEntryTargetDbo]
type CompetitionEntryReservationEntry = record.DataWithID[string, *models4bookius.CompetitionEntryReservationDbo]
type CompetitionEntryRequestEntry = record.DataWithID[string, *models4bookius.CompetitionEntryRequestDbo]

func NewCompetitionEntryTargetEntry(id string) (entry CompetitionEntryTargetEntry) {
	key := record.NewKeyWithID(const4bookius.CompetitionEntryTargetsCollection, id)
	entry.ID, entry.FullID, entry.Key = id, id, key
	entry.Data = new(models4bookius.CompetitionEntryTargetDbo)
	entry.Record = record.NewRecordWithData(key, entry.Data)
	return
}

func NewCompetitionEntryRequestEntry(id string) (entry CompetitionEntryRequestEntry) {
	key := record.NewKeyWithID(const4bookius.CompetitionEntryRequestsCollection, id)
	entry.ID, entry.FullID, entry.Key = id, id, key
	entry.Data = new(models4bookius.CompetitionEntryRequestDbo)
	entry.Record = record.NewRecordWithData(key, entry.Data)
	return
}

func NewCompetitionEntryReservationEntry(id string) (entry CompetitionEntryReservationEntry) {
	key := record.NewKeyWithID(const4bookius.CompetitionEntryReservationsCollection, id)
	entry.ID, entry.FullID, entry.Key = id, id, key
	entry.Data = new(models4bookius.CompetitionEntryReservationDbo)
	entry.Record = record.NewRecordWithData(key, entry.Data)
	return
}
