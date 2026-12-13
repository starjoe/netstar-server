package localusers

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/gorilla/mux"
	"github.com/netbirdio/dex/storage"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/netbirdio/netbird/idp/dex"
	"github.com/netbirdio/netbird/management/server/activity"
	nbcontext "github.com/netbirdio/netbird/management/server/context"
	"github.com/netbirdio/netbird/management/server/permissions/modules"
	"github.com/netbirdio/netbird/management/server/permissions/operations"
	"github.com/netbirdio/netbird/management/server/types"
	"github.com/netbirdio/netbird/shared/auth"
	"github.com/netbirdio/netbird/shared/management/http/util"
)

const (
	temporaryPrefix = "NS-"
	lifetime        = 30 * time.Minute
)

var errDenied = errors.New("local password reset not allowed")

type permissionChecker interface {
	ValidateUserPermissions(context.Context, string, string, modules.Module, operations.Operation) (bool, context.Context, error)
}

type auditLog interface {
	StoreEvent(context.Context, string, string, string, activity.ActivityDescriber, map[string]any)
}

type netstarPasswordReset struct {
	UserID       string `gorm:"primaryKey"`
	AccountID    string
	RevokedAt    int64
	ExpiresAt    int64
	Digest       []byte
	LockedDigest []byte
}

type resetResponse struct {
	TemporaryPassword string    `json:"temporary_password"`
	ExpiresAt         time.Time `json:"expires_at"`
}

// Service coordinates local password resets across Management and embedded Dex.
type Service struct {
	db    *gorm.DB
	store storage.Storage
}

// New prepares the reset ledger without modifying the upstream user or Dex schemas.
func New(db *gorm.DB, store storage.Storage) (*Service, error) {
	if db == nil || store == nil {
		return nil, errors.New("local reset requires Management and Dex storage")
	}
	if err := db.AutoMigrate(&netstarPasswordReset{}); err != nil {
		return nil, fmt.Errorf("initialize password reset ledger: %w", err)
	}
	return &Service{db: db, store: store}, nil
}

// CheckToken rejects local logins that predate the latest administrator reset.
func (service *Service) CheckToken(ctx context.Context, subject string, token *jwt.Token) error {
	if !dex.IsLocalUserID(subject) {
		return nil
	}
	var reset netstarPasswordReset
	if err := service.db.WithContext(ctx).Where("user_id = ?", subject).Find(&reset).Error; err != nil {
		return fmt.Errorf("check local session: %w", err)
	}
	if reset.RevokedAt == 0 {
		return nil
	}
	issued, err := token.Claims.GetIssuedAt()
	if err != nil || issued == nil || issued.Unix() <= reset.RevokedAt {
		return errors.New("local session revoked")
	}
	if claims, ok := token.Claims.(jwt.MapClaims); ok {
		if raw, exists := claims["auth_time"]; exists {
			when, valid := raw.(float64)
			if !valid || int64(when) <= reset.RevokedAt {
				return errors.New("local sign-in revoked")
			}
		}
	}
	if reset.ExpiresAt == 0 {
		return nil
	}
	return service.checkPendingReset(ctx, reset)
}

func (service *Service) checkPendingReset(ctx context.Context, reset netstarPasswordReset) error {
	record, err := service.localPassword(ctx, reset.UserID)
	if err != nil {
		return err
	}
	current := sha256.Sum256(record.Hash)
	if len(reset.LockedDigest) != sha256.Size || bytes.Equal(reset.LockedDigest, current[:]) {
		return errors.New("local password change required")
	}
	return consumeReset(service.db.WithContext(ctx), reset)
}

func consumeReset(db *gorm.DB, reset netstarPasswordReset) error {
	result := db.Model(&netstarPasswordReset{}).
		Where("user_id = ? AND digest = ?", reset.UserID, reset.Digest).
		Updates(map[string]any{"digest": nil, "locked_digest": nil, "expires_at": 0})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return errors.New("password reset already used")
	}
	return nil
}

func activeUser(db *gorm.DB, accountID, userID string) (types.User, error) {
	var user types.User
	err := db.Select("id", "role").Where(
		"id = ? AND account_id = ? AND is_service_user = ? AND blocked = ? AND pending_approval = ?",
		userID, accountID, false, false, false,
	).Take(&user).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return user, errDenied
	}
	return user, err
}

// CanManage checks both the caller's role and the current account's user grants.
func (service *Service) CanManage(ctx context.Context, caller auth.UserAuth, pm permissionChecker) bool {
	if caller.UserId == "" || caller.AccountId == "" || caller.IsPAT || caller.IsChild {
		return false
	}
	allowed, _, err := pm.ValidateUserPermissions(ctx, caller.AccountId, caller.UserId, modules.Users, operations.Update)
	if err != nil || !allowed {
		return false
	}
	actor, err := activeUser(service.db.WithContext(ctx), caller.AccountId, caller.UserId)
	return err == nil && actor.HasAdminPower()
}

// Register installs the admin action on the authenticated Management router.
func (service *Service) Register(router *mux.Router, pm permissionChecker, audit auditLog) {
	router.HandleFunc("/selfhost/users/{userId}/reset-password", func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Cache-Control", "private, no-store")
		ctx := request.Context()
		caller, err := nbcontext.GetUserAuthFromRequest(request)
		if err != nil || !service.CanManage(ctx, caller, pm) {
			util.WriteErrorResponse("permission denied", http.StatusForbidden, writer)
			return
		}
		target := mux.Vars(request)["userId"]
		result, err := service.issue(ctx, caller, target)
		if errors.Is(err, errDenied) {
			util.WriteErrorResponse("user not eligible", http.StatusForbidden, writer)
			return
		}
		if err != nil {
			util.WriteErrorResponse("local password reset unavailable", http.StatusServiceUnavailable, writer)
			return
		}
		audit.StoreEvent(ctx, caller.UserId, target, caller.AccountId, activity.LocalPasswordReset, nil)
		util.WriteJSONObject(ctx, writer, result)
	}).Methods(http.MethodPost)
}

func (service *Service) issue(ctx context.Context, caller auth.UserAuth, target string) (resetResponse, error) {
	if target == caller.UserId || !dex.IsLocalUserID(target) {
		return resetResponse{}, errDenied
	}
	locked, err := bcrypt.GenerateFromPassword([]byte(rand.Text()), bcrypt.DefaultCost)
	if err != nil {
		return resetResponse{}, fmt.Errorf("prepare local password: %w", err)
	}
	temporary := temporaryPrefix + rand.Text() + "9a!"
	lockedDigest := sha256.Sum256(locked)
	var result resetResponse
	if err := ctx.Err(); err != nil {
		return resetResponse{}, err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	err = service.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		lockedRows := tx.Clauses(clause.Locking{Strength: "UPDATE"})
		actor, err := activeUser(lockedRows.Session(&gorm.Session{}), caller.AccountId, caller.UserId)
		if err != nil || !actor.HasAdminPower() {
			return errDenied
		}
		user, err := activeUser(lockedRows.Session(&gorm.Session{}), caller.AccountId, target)
		if err != nil || user.Role != types.UserRoleUser {
			return errDenied
		}
		record, err := service.localPassword(ctx, target)
		if err != nil {
			return err
		}
		now := time.Now().UTC().Truncate(time.Second)
		result = resetResponse{TemporaryPassword: temporary, ExpiresAt: now.Add(lifetime)}
		reset := netstarPasswordReset{
			UserID: target, AccountID: caller.AccountId, RevokedAt: now.Unix(),
			ExpiresAt: result.ExpiresAt.Unix(), Digest: digest(temporary, locked), LockedDigest: lockedDigest[:],
		}
		if err := tx.Clauses(clause.OnConflict{UpdateAll: true}).Create(&reset).Error; err != nil {
			return fmt.Errorf("save local reset: %w", err)
		}
		if err := service.revoke(ctx, record.UserID); err != nil {
			return err
		}
		return service.replace(ctx, record, locked)
	})
	if err != nil {
		return resetResponse{}, err
	}
	return result, nil
}

func digest(temporary string, hash []byte) []byte {
	sum := sha256.Sum256(append([]byte(temporary), hash...))
	return sum[:]
}

func (service *Service) localPassword(ctx context.Context, subject string) (storage.Password, error) {
	records, err := service.store.ListPasswords(ctx)
	if err != nil {
		return storage.Password{}, fmt.Errorf("read local accounts: %w", err)
	}
	for _, record := range records {
		if record.UserID != "" && dex.EncodeDexUserID(record.UserID, dex.LocalConnectorID) == subject {
			return record, nil
		}
	}
	return storage.Password{}, errDenied
}

func (service *Service) replace(ctx context.Context, record storage.Password, hash []byte) error {
	return service.store.UpdatePassword(ctx, record.Email, func(current storage.Password) (storage.Password, error) {
		if current.UserID != record.UserID || !bytes.Equal(current.Hash, record.Hash) {
			return current, errDenied
		}
		current.Hash = hash
		return current, nil
	})
}

func (service *Service) revoke(ctx context.Context, userID string) error {
	if err := service.store.DeleteAuthSession(ctx, userID, dex.LocalConnectorID); err != nil && !errors.Is(err, storage.ErrNotFound) {
		return fmt.Errorf("revoke local login: %w", err)
	}
	offline, err := service.store.GetOfflineSessions(ctx, userID, dex.LocalConnectorID)
	if errors.Is(err, storage.ErrNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read offline sessions: %w", err)
	}
	for _, ref := range offline.Refresh {
		if ref == nil {
			continue
		}
		if err := service.store.DeleteRefresh(ctx, ref.ID); err != nil && !errors.Is(err, storage.ErrNotFound) {
			return fmt.Errorf("revoke offline login: %w", err)
		}
	}
	if err := service.store.DeleteOfflineSessions(ctx, userID, dex.LocalConnectorID); err != nil && !errors.Is(err, storage.ErrNotFound) {
		return fmt.Errorf("clear offline login: %w", err)
	}
	return nil
}

func (reset netstarPasswordReset) valid(temporary string, record storage.Password) bool {
	return reset.ExpiresAt > time.Now().Unix() &&
		subtle.ConstantTimeCompare(reset.Digest, digest(temporary, record.Hash)) == 1
}
