package dao

import (
	"errors"
	"h-ui/model/constant"
	"h-ui/model/entity"

	"gorm.io/gorm"
)

const subscriptionSourceSchema = `CREATE TABLE IF NOT EXISTS subscription_source (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    account_id INTEGER NOT NULL REFERENCES account(id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    url TEXT NOT NULL,
    snapshot TEXT NOT NULL,
    status TEXT NOT NULL,
    last_success_at INTEGER NOT NULL,
    last_attempt_at INTEGER NOT NULL,
    revision INTEGER NOT NULL,
    UNIQUE (account_id, url)
);`

var (
	ErrSubscriptionSourceNotFound = errors.New("subscription source not found")
	ErrSubscriptionSourceConflict = errors.New("subscription source changed, reload and retry")
	errDuplicateSubscriptionURL   = errors.New("subscription link already added to this account")
)

func subscriptionSourceError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, gorm.ErrRecordNotFound):
		return ErrSubscriptionSourceNotFound
	case errors.Is(err, gorm.ErrDuplicatedKey):
		return errDuplicateSubscriptionURL
	default:
		return errors.New(constant.SysError)
	}
}

func ListSubscriptionSources(accountID int64) ([]entity.SubscriptionSource, error) {
	sources := make([]entity.SubscriptionSource, 0)
	err := sqliteDB.Where("account_id = ?", accountID).Order("id").Find(&sources).Error
	return sources, subscriptionSourceError(err)
}

func GetSubscriptionSource(accountID, sourceID int64) (entity.SubscriptionSource, error) {
	var source entity.SubscriptionSource
	err := sqliteDB.Where("account_id = ? AND id = ?", accountID, sourceID).First(&source).Error
	return source, subscriptionSourceError(err)
}

func CheckSubscriptionSourceURL(accountID, sourceID int64, url string) error {
	var count int64
	err := sqliteDB.Model(&entity.SubscriptionSource{}).
		Where("account_id = ? AND url = ? AND id <> ?", accountID, url, sourceID).Count(&count).Error
	if err != nil {
		return subscriptionSourceError(err)
	}
	if count > 0 {
		return errDuplicateSubscriptionURL
	}
	return nil
}

func CreateSubscriptionSource(source *entity.SubscriptionSource, limit int64) error {
	// The account and limit checks share the insert transaction with account deletion.
	return sqliteDB.Transaction(func(tx *gorm.DB) error {
		var account entity.Account
		if err := tx.Select("id").First(&account, source.AccountID).Error; err != nil {
			return subscriptionSourceError(err)
		}
		var count int64
		if err := tx.Model(source).Where("account_id = ?", source.AccountID).Count(&count).Error; err != nil {
			return subscriptionSourceError(err)
		}
		if count >= limit {
			return errors.New("too many subscription sources for this account")
		}
		return subscriptionSourceError(tx.Create(source).Error)
	})
}

func UpdateSubscriptionSource(source entity.SubscriptionSource) error {
	result := sqliteDB.Model(&entity.SubscriptionSource{}).
		Where("account_id = ? AND id = ? AND revision = ?", source.AccountID, source.ID, source.Revision).
		Updates(map[string]interface{}{
			"name": source.Name, "url": source.URL, "snapshot": source.Snapshot, "status": source.Status,
			"last_success_at": source.LastSuccessAt, "last_attempt_at": source.LastAttemptAt,
			"revision": gorm.Expr("revision + 1"),
		})
	if result.Error != nil {
		return subscriptionSourceError(result.Error)
	}
	if result.RowsAffected == 0 {
		return ErrSubscriptionSourceConflict
	}
	return nil
}

func DeleteSubscriptionSource(accountID, sourceID int64) error {
	result := sqliteDB.Where("account_id = ? AND id = ?", accountID, sourceID).Delete(&entity.SubscriptionSource{})
	if result.Error != nil {
		return subscriptionSourceError(result.Error)
	}
	if result.RowsAffected == 0 {
		return ErrSubscriptionSourceNotFound
	}
	return nil
}

func ListDueSubscriptionSources(before int64) ([]entity.SubscriptionSource, error) {
	var sources []entity.SubscriptionSource
	err := sqliteDB.Where("last_attempt_at <= ? AND account_id IN (SELECT id FROM account WHERE deleted = 0)", before).
		Order("id").Find(&sources).Error
	return sources, subscriptionSourceError(err)
}
