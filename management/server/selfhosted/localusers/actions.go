package localusers

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/gorilla/mux"
	"github.com/netbirdio/dex/storage"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/netbirdio/netbird/idp/dex"
	"github.com/netbirdio/netbird/management/server/activity"
	nbcontext "github.com/netbirdio/netbird/management/server/context"
	"github.com/netbirdio/netbird/management/server/idp"
	"github.com/netbirdio/netbird/management/server/types"
	"github.com/netbirdio/netbird/shared/auth"
	"github.com/netbirdio/netbird/shared/management/http/util"
)

var (
	errConflict = errors.New("local account state has changed")
	errInvalid  = errors.New("invalid local account request")
	errThrottle = errors.New("too many confirmation attempts")
)

type memberAction struct {
	ExpectedEmail string `json:"expected_email"`
	ExpectedName  string `json:"expected_name"`
	Name          string `json:"name"`
	Email         string `json:"email"`
	Password      string `json:"current_password"`
}

func (service *Service) Capabilities(ctx context.Context, caller auth.UserAuth, pm permissionChecker, flags map[string]any) {
	if !caller.IsPAT && !caller.IsChild && dex.IsLocalUserID(caller.UserId) {
		flags["local_password_min_length"] = service.minLength
	}
	if !service.CanManage(ctx, caller, pm) {
		return
	}
	actor, err := activeUser(service.db.WithContext(ctx), caller.AccountId, caller.UserId)
	if err != nil || !actor.HasAdminPower() {
		return
	}
	_, sqlBacked := service.store.(profileStore)
	owner := actor.Role == types.UserRoleOwner && dex.IsLocalUserID(actor.Id)
	flags["local_password_reset"] = true
	flags["local_reset_ttl_seconds"] = int(service.ttl.Seconds())
	flags["local_profile_edit"] = sqlBacked
	flags["local_email_edit"] = sqlBacked && owner
	flags["local_session_revoke"] = true
	flags["local_mfa_reset"] = owner && service.mfaEnabled(ctx, service.db.WithContext(ctx), caller.AccountId)
}

func (service *Service) mfaEnabled(ctx context.Context, db *gorm.DB, account string) bool {
	var enabled bool
	if err := db.Table("accounts").Select("settings_local_mfa_enabled").Where("id = ?", account).Scan(&enabled).Error; err != nil || !enabled {
		return false
	}
	for _, clientID := range []string{idp.StaticClientDashboard, idp.StaticClientCLI} {
		client, err := service.store.GetClient(ctx, clientID)
		if err != nil || !slices.Contains(client.MFAChain, idp.DefaultTOTPAuthenticatorID) {
			return false
		}
	}
	return true
}

func (service *Service) lockMember(ctx context.Context, tx *gorm.DB, caller auth.UserAuth, target string) (types.User, storage.Password, error) {
	if caller.UserId == target || !dex.IsLocalUserID(target) || caller.IsChild || caller.IsPAT {
		return types.User{}, storage.Password{}, errDenied
	}
	locked := tx.Clauses(clause.Locking{Strength: "UPDATE"})
	actor, err := activeUser(locked.Session(&gorm.Session{}), caller.AccountId, caller.UserId)
	if err != nil || !actor.HasAdminPower() {
		return types.User{}, storage.Password{}, errDenied
	}
	user, err := activeUser(locked.Session(&gorm.Session{}), caller.AccountId, target)
	if err != nil || user.Role != types.UserRoleUser {
		return types.User{}, storage.Password{}, errDenied
	}
	record, err := service.localPassword(ctx, target)
	return actor, record, err
}

func (service *Service) confirmOwner(ctx context.Context, actor types.User, password string) error {
	if actor.Role != types.UserRoleOwner || !dex.IsLocalUserID(actor.Id) || password == "" || len(password) > 72 {
		return errDenied
	}
	if !service.reauth.Allow() {
		return errThrottle
	}
	record, err := service.localPassword(ctx, actor.Id)
	if err != nil || bcrypt.CompareHashAndPassword(record.Hash, []byte(password)) != nil {
		return errDenied
	}
	return nil
}

func (service *Service) registerActions(router *mux.Router, pm permissionChecker, audit auditLog) {
	for path, event := range map[string]activity.Activity{
		"profile":         activity.LocalProfileUpdated,
		"reset-mfa":       activity.LocalMFAReset,
		"revoke-sessions": activity.LocalSessionsRevoked,
	} {
		router.HandleFunc("/selfhost/users/{userId}/"+path, func(writer http.ResponseWriter, request *http.Request) {
			writer.Header().Set("Cache-Control", "private, no-store")
			ctx := request.Context()
			caller, err := nbcontext.GetUserAuthFromRequest(request)
			if err != nil || !service.CanManage(ctx, caller, pm) {
				writeActionError(writer, errDenied)
				return
			}
			var input memberAction
			decoder := json.NewDecoder(http.MaxBytesReader(writer, request.Body, 4096))
			decoder.DisallowUnknownFields()
			if decoder.Decode(&input) != nil || decoder.Decode(new(any)) != io.EOF || input.ExpectedEmail == "" {
				writeActionError(writer, errInvalid)
				return
			}
			target := mux.Vars(request)["userId"]
			if err := service.applyAction(ctx, caller, target, event, input); err != nil {
				writeActionError(writer, err)
				return
			}
			audit.StoreEvent(ctx, caller.UserId, target, caller.AccountId, event, nil)
			util.WriteJSONObject(ctx, writer, map[string]bool{"success": true})
		}).Methods(http.MethodPost)
	}
}

func writeActionError(writer http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, errDenied):
		util.WriteErrorResponse("permission or confirmation denied", http.StatusForbidden, writer)
	case errors.Is(err, errInvalid):
		util.WriteErrorResponse("invalid account details", http.StatusBadRequest, writer)
	case errors.Is(err, errConflict):
		util.WriteErrorResponse("account changed or action unavailable", http.StatusConflict, writer)
	case errors.Is(err, errThrottle):
		writer.Header().Set("Retry-After", "12")
		util.WriteErrorResponse("too many attempts", http.StatusTooManyRequests, writer)
	default:
		util.WriteErrorResponse("local account update unavailable", http.StatusServiceUnavailable, writer)
	}
}

func (service *Service) applyAction(ctx context.Context, caller auth.UserAuth, target string, event activity.Activity, input memberAction) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	var compensate func() error
	err := service.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		actor, record, err := service.lockMember(ctx, tx, caller, target)
		if err != nil {
			return err
		}
		if !strings.EqualFold(input.ExpectedEmail, record.Email) {
			return errConflict
		}
		switch event {
		case activity.LocalProfileUpdated:
			compensate, err = service.editProfile(ctx, tx, caller, actor, target, record, input)
			return err
		case activity.LocalMFAReset:
			if err := service.confirmOwner(ctx, actor, input.Password); err != nil {
				return err
			}
			if !service.mfaEnabled(ctx, tx, caller.AccountId) {
				return errDenied
			}
			compensate, err = service.resetAuthenticator(ctx, tx, caller.AccountId, target, record)
			return err
		case activity.LocalSessionsRevoked:
			return service.endSessions(ctx, tx, caller.AccountId, target, record)
		default:
			return errDenied
		}
	})
	if err != nil && compensate != nil {
		return errors.Join(err, compensate())
	}
	return err
}

func (service *Service) endSessions(ctx context.Context, tx *gorm.DB, account, target string, record storage.Password) error {
	cutoff := netstarPasswordReset{UserID: target, AccountID: account, RevokedAt: time.Now().Unix()}
	if err := tx.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "user_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"revoked_at"}),
	}).Create(&cutoff).Error; err != nil {
		return err
	}
	return service.revoke(ctx, record.UserID)
}

func (service *Service) resetAuthenticator(ctx context.Context, tx *gorm.DB, account, target string, record storage.Password) (func() error, error) {
	identity, err := service.store.GetUserIdentity(ctx, record.UserID, dex.LocalConnectorID)
	if errors.Is(err, storage.ErrNotFound) {
		return nil, errConflict
	}
	if err != nil {
		return nil, err
	}
	previous := identity.MFASecrets[idp.DefaultTOTPAuthenticatorID]
	if previous == nil || !previous.Confirmed {
		return nil, errConflict
	}
	if err := service.endSessions(ctx, tx, account, target, record); err != nil {
		return nil, err
	}
	err = service.store.UpdateUserIdentity(ctx, record.UserID, dex.LocalConnectorID, func(current storage.UserIdentity) (storage.UserIdentity, error) {
		if secret := current.MFASecrets[idp.DefaultTOTPAuthenticatorID]; secret == nil || *secret != *previous {
			return current, errConflict
		}
		current.MFASecrets = maps.Clone(current.MFASecrets)
		delete(current.MFASecrets, idp.DefaultTOTPAuthenticatorID)
		return current, nil
	})
	if err != nil {
		return nil, err
	}
	return func() error {
		restore, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		return service.store.UpdateUserIdentity(restore, record.UserID, dex.LocalConnectorID, func(current storage.UserIdentity) (storage.UserIdentity, error) {
			if current.MFASecrets[idp.DefaultTOTPAuthenticatorID] != nil {
				return current, errConflict
			}
			restored := make(map[string]*storage.MFASecret, len(current.MFASecrets)+1)
			maps.Copy(restored, current.MFASecrets)
			restored[idp.DefaultTOTPAuthenticatorID] = previous
			current.MFASecrets = restored
			return current, nil
		})
	}, nil
}
