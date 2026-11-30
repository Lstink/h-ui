package dao

import (
	"errors"
	"fmt"
	"github.com/sirupsen/logrus"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"h-ui/model/constant"
	"h-ui/model/dto"
	"h-ui/model/entity"
	"time"
)

func SaveAccount(account entity.Account) (int64, error) {
	err := sqliteDB.Transaction(func(tx *gorm.DB) error {
		if err := checkConnectionPassword(tx, *account.ConPass, nil); err != nil {
			return err
		}
		if err := tx.Create(&account).Error; err != nil {
			logrus.Error(err)
			return errors.New(constant.SysError)
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return *account.Id, nil
}

func checkConnectionPassword(tx *gorm.DB, password string, excludeIDs []int64) error {
	query := tx.Model(&entity.Account{}).Where("con_pass = ?", password)
	if len(excludeIDs) > 0 {
		query = query.Where("id not in ?", excludeIDs)
	}
	var count int64
	if err := query.Count(&count).Error; err != nil {
		logrus.Error(err)
		return errors.New(constant.SysError)
	}
	if count > 0 {
		return errors.New("connection password already in use")
	}
	return nil
}

func DeleteAccount(ids []int64) error {
	err := sqliteDB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("account_id in ?", ids).Delete(&entity.SubscriptionSource{}).Error; err != nil {
			return err
		}
		return tx.Where("id in ?", ids).Delete(&entity.Account{}).Error
	})
	if err != nil {
		logrus.Error(err)
		return errors.New(constant.SysError)
	}
	return nil
}

func UpdateAccount(ids []int64, updates map[string]interface{}) error {
	if len(updates) == 0 {
		return nil
	}
	updates["update_time"] = time.Now().Format("2006-01-02 15:04:05")
	update := func(tx *gorm.DB) error {
		if err := tx.Model(&entity.Account{}).Where("id in ?", ids).Updates(updates).Error; err != nil {
			logrus.Error(err)
			return errors.New(constant.SysError)
		}
		return nil
	}
	password, changesPassword := updates["con_pass"].(string)
	if !changesPassword {
		return update(sqliteDB)
	}
	return sqliteDB.Transaction(func(tx *gorm.DB) error {
		if err := checkConnectionPassword(tx, password, ids); err != nil {
			return err
		}
		return update(tx)
	})
}

func SetAccountSubscriptionTokenIfMissing(id int64, token string) error {
	return sqliteDB.Model(&entity.Account{}).
		Where("id = ? and subscription_token is null", id).
		UpdateColumn("subscription_token", token).Error
}

func UpsertAccount(accounts []entity.Account) error {
	assignments := clause.AssignmentColumns([]string{"pass", "con_pass", "quota", "download", "upload", "expire_time", "kick_util_time", "device_no", "role", "deleted", "create_time", "update_time", "login_at", "con_at", "remark"})
	assignments = append(assignments, clause.Assignment{
		Column: clause.Column{Name: "subscription_token"},
		Value:  gorm.Expr("coalesce(excluded.subscription_token, account.subscription_token)"),
	})
	return sqliteDB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "username"}},
			DoUpdates: assignments,
		}).CreateInBatches(accounts, 100).Error; err != nil {
			logrus.Error(err)
			return errors.New(constant.SysError)
		}
		for _, account := range accounts {
			if account.ConPass == nil || *account.ConPass == "" {
				continue
			}
			var count int64
			if err := tx.Model(&entity.Account{}).Where("con_pass = ?", *account.ConPass).Count(&count).Error; err != nil {
				return errors.New(constant.SysError)
			}
			if count > 1 {
				return errors.New("connection password already in use")
			}
		}
		return nil
	})
}

func UpdateAccountTraffic(username string, download int64, upload int64) error {
	if upload != 0 || download != 0 {
		updates := map[string]interface{}{}
		if download != 0 {
			updates["download"] = gorm.Expr("download + ?", download)
		}
		if upload != 0 {
			updates["upload"] = gorm.Expr("upload + ?", upload)
		}
		updates["update_time"] = time.Now().Format("2006-01-02 15:04:05")
		if tx := sqliteDB.Model(&entity.Account{}).
			Where("username = ?", username).
			Updates(updates); tx.Error != nil {
			logrus.Errorf("%v", tx.Error)
			return errors.New(constant.SysError)
		}
	}
	return nil
}

func GetAccount(query interface{}, args ...interface{}) (entity.Account, error) {
	var account entity.Account
	if tx := sqliteDB.Model(&entity.Account{}).
		Where(query, args...).First(&account); tx.Error != nil {
		if tx.Error == gorm.ErrRecordNotFound {
			return account, errors.New(constant.WrongPassword)
		}
		logrus.Errorf("%v", tx.Error)
		return account, errors.New(constant.SysError)
	}
	return account, nil
}

func PageAccount(accountPageDto dto.AccountPageDto) ([]entity.Account, int64, error) {
	var accounts []entity.Account
	var total int64
	tx := sqliteDB.Model(&entity.Account{})
	if accountPageDto.Username != nil && *accountPageDto.Username != "" {
		tx.Where("username like ?", fmt.Sprintf("%%%s%%", *accountPageDto.Username))
	}
	if accountPageDto.Deleted != nil {
		tx.Where("deleted = ?", *accountPageDto.Deleted)
	}
	if accountPageDto.Remark != nil && *accountPageDto.Remark != "" {
		tx.Where("remark like ?", fmt.Sprintf("%%%s%%", *accountPageDto.Remark))
	}
	tx.Count(&total)
	if tx.Scopes(Paginate(accountPageDto.PageNum, accountPageDto.PageSize)).
		Order("role,create_time desc").
		Find(&accounts); tx.Error != nil {
		logrus.Errorf("%v", tx.Error)
		return accounts, 0, errors.New(constant.SysError)
	}
	return accounts, total, nil
}

func ListAccount(query interface{}, args ...interface{}) ([]entity.Account, error) {
	var accounts []entity.Account
	if tx := sqliteDB.Model(&entity.Account{}).
		Where(query, args...).Order("role,create_time desc").Find(&accounts); tx.Error != nil {
		logrus.Errorf("%v", tx.Error)
		return accounts, errors.New(constant.SysError)
	}
	return accounts, nil
}

const activeExpiration = "(expire_time = ? OR expire_time > ?)"

func GetAccountForConnection(password string, now int64) (entity.Account, error) {
	return GetAccount("con_pass = ? AND deleted = 0 AND (quota < 0 OR quota > download + upload) AND "+activeExpiration+" AND ? > kick_util_time",
		password, constant.NoAccountExpiration, now, now)
}

func ListAccountsToKick(usernames []string, now int64) ([]entity.Account, error) {
	return ListAccount("username IN ? AND (deleted = 1 OR (quota > 0 AND quota < download + upload) OR NOT "+activeExpiration+" OR ? < kick_util_time)",
		usernames, constant.NoAccountExpiration, now, now)
}
