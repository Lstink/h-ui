package entity

type SubscriptionSource struct {
	ID            int64 `gorm:"primaryKey"`
	AccountID     int64
	Name          string
	URL           string `json:"-"`
	Snapshot      string `json:"-"`
	Status        string
	LastSuccessAt int64
	LastAttemptAt int64
	Revision      int64
}
