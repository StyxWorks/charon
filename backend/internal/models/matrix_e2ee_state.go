package models

import "time"

// MatrixE2EEState is the end-to-end encryption data of one Matrix notification provider. No field
// is exposed directly; API views are separate structs.
type MatrixE2EEState struct {
	ID         string `gorm:"primaryKey;type:text" json:"-"` // the NotificationProvider's ID
	Generation string `gorm:"type:text;not null" json:"-"`   // replaced to refuse writes begun before a change

	// PickleKeyEnc is the key that seals State, itself sealed with Charon's encryption key.
	PickleKeyEnc     string `gorm:"column:pickle_key_enc;type:text;not null" json:"-"`
	PickleKeyVersion int    `gorm:"column:pickle_key_version;not null" json:"-"`

	State    []byte `gorm:"type:blob" json:"-"`          // opaque; NULL until first saved
	Revision uint64 `gorm:"not null;default:0" json:"-"` // compare-and-swap counter for State

	AllowedUsers []string   `gorm:"type:text;serializer:json" json:"-"` // Matrix user IDs that may read
	OnFailure    string     `gorm:"type:text" json:"-"`                 // skip, notice or plain
	SetupAt      *time.Time `json:"-"`                                  // nil until setup succeeded
	BotUserID    string     `gorm:"type:text" json:"-"`                 // the bot's own Matrix ID as of setup; empty when not known

	CreatedAt time.Time `json:"-"`
	UpdatedAt time.Time `json:"-"`
}

// TableName names the table; GORM's default would split "E2EE" into separate words.
func (MatrixE2EEState) TableName() string { return "matrix_e2ee_states" }
