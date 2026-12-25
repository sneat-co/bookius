package dal4bookius

import (
	"github.com/dal-go/record"
	"github.com/sneat-co/bookius/backend/const4bookius"
	"github.com/sneat-co/bookius/backend/models4bookius"
)

type CompetitionEntryTargetEntry = record.DataWithID[string, *models4bookius.CompetitionEntryTargetDbo]
type CompetitionEntryReservationEntry = record.DataWithID[string, *models4bookius.CompetitionEntryReservationDbo]
type CompetitionEntryRequestEntry = record.DataWithID[string, *models4bookius.CompetitionEntryRequestDbo]

func NewCompetitionEntryTargetEntry(id string) CompetitionEntryTargetEntry {
	return newEntry(id, id, record.NewKeyWithID(const4bookius.CompetitionEntryTargetsCollection, id), new(models4bookius.CompetitionEntryTargetDbo))
}

func NewCompetitionEntryRequestEntry(id string) CompetitionEntryRequestEntry {
	return newEntry(id, id, record.NewKeyWithID(const4bookius.CompetitionEntryRequestsCollection, id), new(models4bookius.CompetitionEntryRequestDbo))
}

func NewCompetitionEntryReservationEntry(id string) CompetitionEntryReservationEntry {
	return newEntry(id, id, record.NewKeyWithID(const4bookius.CompetitionEntryReservationsCollection, id), new(models4bookius.CompetitionEntryReservationDbo))
}
