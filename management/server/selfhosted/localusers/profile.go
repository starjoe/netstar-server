package localusers

import (
	"context"
	"database/sql"
	"errors"
	"net/mail"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/netbirdio/dex/storage"
	"gorm.io/gorm"

	"github.com/netbirdio/netbird/management/server/types"
	"github.com/netbirdio/netbird/shared/auth"
)

type profileStore interface {
	Exec(string, ...any) (sql.Result, error)
}

func validateProfile(input memberAction) error {
	if input.Name == "" || utf8.RuneCountInString(input.Name) > 100 || strings.IndexFunc(input.Name, unicode.IsControl) >= 0 {
		return errInvalid
	}
	address, err := mail.ParseAddress(input.Email)
	if err != nil || address.Address != input.Email || len(input.Email) > 254 || strings.ContainsAny(input.Email, " \r\n\t") {
		return errInvalid
	}
	return nil
}

func (service *Service) editProfile(ctx context.Context, tx *gorm.DB, caller auth.UserAuth, actor types.User, target string, record storage.Password, input memberAction) (func() error, error) {
	store, ok := service.store.(profileStore)
	if !ok {
		return nil, errDenied
	}
	input.Email = strings.ToLower(strings.TrimSpace(input.Email))
	input.Name = strings.TrimSpace(input.Name)
	if err := validateProfile(input); err != nil {
		return nil, err
	}
	var current types.User
	if err := tx.Select("email", "name").Where("id = ? AND account_id = ?", target, caller.AccountId).Take(&current).Error; err != nil {
		return nil, err
	}
	if err := current.DecryptSensitiveData(service.encrypt); err != nil {
		return nil, err
	}
	if current.Name != input.ExpectedName || !strings.EqualFold(current.Email, record.Email) {
		return nil, errConflict
	}
	next := record
	next.Username, next.Name, next.Email = input.Name, input.Name, input.Email
	if record.Email != input.Email {
		if err := service.confirmOwner(ctx, actor, input.Password); err != nil {
			return nil, err
		}
		if err := service.emailAvailable(ctx, tx, caller.AccountId, target, input.Email); err != nil {
			return nil, err
		}
		if err := service.endSessions(ctx, tx, caller.AccountId, target, record); err != nil {
			return nil, err
		}
		next.EmailVerified = new(bool)
	} else if current.Name == input.Name {
		return nil, errInvalid
	}
	update := types.User{Email: input.Email, Name: input.Name}
	if err := update.EncryptSensitiveData(service.encrypt); err != nil {
		return nil, err
	}
	result := tx.Model(&types.User{}).Where("id = ? AND account_id = ?", target, caller.AccountId).
		Updates(map[string]any{"name": update.Name, "email": update.Email})
	if result.Error != nil {
		return nil, result.Error
	}
	if result.RowsAffected != 1 {
		return nil, errConflict
	}
	if err := updateLogin(store, record, next); err != nil {
		return nil, err
	}
	return func() error { return updateLogin(store, next, record) }, nil
}

func updateLogin(store profileStore, previous, next storage.Password) error {
	result, err := store.Exec(`UPDATE password SET email = $1, username = $2, name = $3, email_verified = $4
		WHERE user_id = $5 AND email = $6 AND username = $7 AND name = $8 AND hash = $9
		AND (email_verified = $10 OR (email_verified IS NULL AND $11))`,
		next.Email, next.Username, next.Name, next.EmailVerified,
		previous.UserID, previous.Email, previous.Username, previous.Name, previous.Hash, previous.EmailVerified, previous.EmailVerified == nil)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count != 1 {
		return errConflict
	}
	return nil
}

func (service *Service) emailAvailable(ctx context.Context, tx *gorm.DB, account, target, email string) error {
	if _, err := service.store.GetPassword(ctx, email); !errors.Is(err, storage.ErrNotFound) {
		if err != nil {
			return err
		}
		return errConflict
	}
	var pending int64
	if err := tx.Model(&netstarPasswordReset{}).Where("user_id = ? AND expires_at > 0", target).Count(&pending).Error; err != nil {
		return err
	}
	if pending != 0 {
		return errConflict
	}
	var users []types.User
	if err := tx.Select("email").Where("account_id = ? AND id <> ?", account, target).Find(&users).Error; err != nil {
		return err
	}
	for _, user := range users {
		if err := user.DecryptSensitiveData(service.encrypt); err != nil {
			return err
		}
		if strings.EqualFold(email, user.Email) {
			return errConflict
		}
	}
	var invites []types.UserInviteRecord
	if err := tx.Select("email").Where("account_id = ?", account).Find(&invites).Error; err != nil {
		return err
	}
	for _, invite := range invites {
		if err := invite.DecryptSensitiveData(service.encrypt); err != nil {
			return err
		}
		if strings.EqualFold(email, invite.Email) {
			return errConflict
		}
	}
	return nil
}
