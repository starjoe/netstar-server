package localusers

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/gorilla/mux"
	"github.com/netbirdio/dex/storage"
	"github.com/netbirdio/dex/storage/memory"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/netbirdio/netbird/idp/dex"
	"github.com/netbirdio/netbird/management/server/activity"
	nbcontext "github.com/netbirdio/netbird/management/server/context"
	"github.com/netbirdio/netbird/management/server/permissions/modules"
	"github.com/netbirdio/netbird/management/server/permissions/operations"
	"github.com/netbirdio/netbird/management/server/types"
	"github.com/netbirdio/netbird/shared/auth"
)

type grants bool

func (allowed grants) ValidateUserPermissions(ctx context.Context, _, _ string, module modules.Module, op operations.Operation) (bool, context.Context, error) {
	return bool(allowed) && module == modules.Users && op == operations.Update, ctx, nil
}

type auditEvents []activity.Event

func (events *auditEvents) StoreEvent(_ context.Context, actor, user, account string, code activity.ActivityDescriber, meta map[string]any) {
	*events = append(*events, activity.Event{InitiatorID: actor, TargetID: user, AccountID: account, Activity: code.(activity.Activity), Meta: meta})
}

const testEmail = "person@example.test"

func setup(t *testing.T) (*Service, auth.UserAuth, string) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	conn, err := db.DB()
	require.NoError(t, err)
	conn.SetMaxOpenConns(1)
	t.Cleanup(func() { require.NoError(t, conn.Close()) })
	require.NoError(t, db.AutoMigrate(&types.User{}))
	store := memory.New(slog.New(slog.NewTextHandler(io.Discard, nil)))
	service, err := New(db, store, "")
	require.NoError(t, err)
	ctx := t.Context()
	actor := auth.UserAuth{UserId: "admin", AccountId: "account"}
	target := dex.EncodeDexUserID("person", dex.LocalConnectorID)
	require.NoError(t, db.Create(&types.User{Id: actor.UserId, AccountID: actor.AccountId, Role: types.UserRoleAdmin}).Error)
	require.NoError(t, db.Create(&types.User{Id: target, AccountID: actor.AccountId, Role: types.UserRoleUser}).Error)
	hash, err := bcrypt.GenerateFromPassword([]byte("Previous1!"), bcrypt.MinCost)
	require.NoError(t, err)
	require.NoError(t, store.CreatePassword(ctx, storage.Password{Email: testEmail, UserID: "person", Hash: hash}))
	require.NoError(t, store.CreateAuthRequest(ctx, storage.AuthRequest{
		ID: "state", ConnectorID: dex.LocalConnectorID, Expiry: time.Now().Add(time.Minute),
	}))
	return service, actor, target
}

func postReset(service *Service, actor auth.UserAuth, target string, allow bool, events *auditEvents) *httptest.ResponseRecorder {
	router := mux.NewRouter()
	service.Register(router, grants(allow), events)
	request := httptest.NewRequest(http.MethodPost, "/selfhost/users/"+target+"/reset-password", nil)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, nbcontext.SetUserAuthInRequest(request, actor))
	return recorder
}

func postLogin(handler http.Handler, temporary, password, confirmation string) *httptest.ResponseRecorder {
	form := url.Values{"login": {testEmail}, "password": {temporary}}
	if password != "" {
		form.Set("netstar_reset", "1")
		form.Set("new_password", password)
		form.Set("confirm_password", confirmation)
	}
	request := httptest.NewRequest(http.MethodPost, "/oauth2/auth/local/login?state=state", strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("Accept-Language", "zh-CN")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}

func TestAdminReset(t *testing.T) {
	service, actor, target := setup(t)
	ctx := t.Context()
	store := service.store
	require.NoError(t, store.CreateAuthSession(ctx, storage.AuthSession{UserID: "person", ConnectorID: dex.LocalConnectorID}))
	require.NoError(t, store.CreateRefresh(ctx, storage.RefreshToken{ID: "refresh"}))
	require.NoError(t, store.CreateOfflineSessions(ctx, storage.OfflineSessions{
		UserID: "person", ConnID: dex.LocalConnectorID,
		Refresh: map[string]*storage.RefreshTokenRef{"dashboard": {ID: "refresh"}},
	}))
	require.NoError(t, store.CreateUserIdentity(ctx, storage.UserIdentity{
		UserID: "person", ConnectorID: dex.LocalConnectorID,
		MFASecrets: map[string]*storage.MFASecret{"totp": {Confirmed: true}},
	}))
	var events auditEvents
	response := postReset(service, actor, target, true, &events)
	require.Equal(t, http.StatusOK, response.Code)
	require.Contains(t, response.Header().Get("Cache-Control"), "no-store")
	var result resetResponse
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &result))
	require.WithinDuration(t, time.Now().Add(lifetime), result.ExpiresAt, 2*time.Second)
	require.Len(t, events, 1)
	require.Equal(t, actor.UserId, events[0].InitiatorID)
	require.Equal(t, activity.LocalPasswordReset, events[0].Activity)
	require.Equal(t, target, events[0].TargetID)
	require.Nil(t, events[0].Meta)
	_, err := store.GetAuthSession(ctx, "person", dex.LocalConnectorID)
	require.ErrorIs(t, err, storage.ErrNotFound)
	_, err = store.GetRefresh(ctx, "refresh")
	require.ErrorIs(t, err, storage.ErrNotFound)
	_, err = store.GetOfflineSessions(ctx, "person", dex.LocalConnectorID)
	require.ErrorIs(t, err, storage.ErrNotFound)
	identity, err := store.GetUserIdentity(ctx, "person", dex.LocalConnectorID)
	require.NoError(t, err)
	require.True(t, identity.MFASecrets["totp"].Confirmed)
	record, err := store.GetPassword(ctx, testEmail)
	require.NoError(t, err)
	require.Error(t, bcrypt.CompareHashAndPassword(record.Hash, []byte("Previous1!")))
	require.Error(t, bcrypt.CompareHashAndPassword(record.Hash, []byte(result.TemporaryPassword)))

	reopened, err := New(service.db, store, "")
	require.NoError(t, err)
	login := reopened.LoginHandler(http.NotFoundHandler(), &events)
	form := postLogin(login, result.TemporaryPassword, "", "")
	require.Equal(t, http.StatusOK, form.Code)
	require.Contains(t, form.Body.String(), "设置新密码")
	require.NotContains(t, form.Body.String(), result.TemporaryPassword)
	require.Contains(t, form.Header().Get("Cache-Control"), "no-store")
	for _, bad := range []string{"weak", "lowercase123!", result.TemporaryPassword, strings.Repeat("A9!", 25)} {
		require.Contains(t, postLogin(login, result.TemporaryPassword, bad, bad).Body.String(), `role="alert"`)
	}
	const newPassword = "Updated2026!"
	require.Contains(t, postLogin(login, result.TemporaryPassword, newPassword, "mismatch").Body.String(), `role="alert"`)
	require.Equal(t, http.StatusSeeOther, postLogin(login, result.TemporaryPassword, newPassword, newPassword).Code)
	require.Equal(t, http.StatusBadRequest, postLogin(login, result.TemporaryPassword, newPassword, newPassword).Code)
	require.Len(t, events, 2)
	require.Equal(t, activity.UserPasswordChanged, events[1].Activity)
	record, err = store.GetPassword(ctx, testEmail)
	require.NoError(t, err)
	require.NoError(t, bcrypt.CompareHashAndPassword(record.Hash, []byte(newPassword)))
}

func TestResetRestrictions(t *testing.T) {
	service, actor, target := setup(t)
	var events auditEvents
	blocked := func(caller auth.UserAuth, user string, granted bool) {
		t.Helper()
		require.Equal(t, http.StatusForbidden, postReset(service, caller, user, granted, &events).Code)
	}
	blocked(actor, target, false)
	blocked(actor, actor.UserId, true)
	blocked(actor, dex.EncodeDexUserID("person", "external"), true)
	blocked(auth.UserAuth{UserId: actor.UserId, AccountId: actor.AccountId, IsPAT: true}, target, true)
	blocked(auth.UserAuth{UserId: actor.UserId, AccountId: actor.AccountId, IsChild: true}, target, true)
	for _, change := range []map[string]any{
		{"role": types.UserRoleOwner}, {"role": types.UserRoleAdmin}, {"role": types.UserRoleNetworkAdmin},
		{"is_service_user": true}, {"blocked": true}, {"pending_approval": true}, {"account_id": "other"},
	} {
		require.NoError(t, service.db.Model(&types.User{}).Where("id = ?", target).Updates(change).Error)
		blocked(actor, target, true)
		require.NoError(t, service.db.Model(&types.User{}).Where("id = ?", target).Updates(map[string]any{
			"role": types.UserRoleUser, "is_service_user": false, "blocked": false, "pending_approval": false, "account_id": actor.AccountId,
		}).Error)
	}
	require.NoError(t, service.db.Model(&types.User{}).Where("id = ?", actor.UserId).Update("role", types.UserRoleUser).Error)
	blocked(actor, target, true)
	require.Empty(t, events)
	record, err := service.store.GetPassword(t.Context(), testEmail)
	require.NoError(t, err)
	require.NoError(t, bcrypt.CompareHashAndPassword(record.Hash, []byte("Previous1!")))
}

func (service *Service) issue(ctx context.Context, caller auth.UserAuth, target string) (resetResponse, error) {
	return service.issueForEmail(ctx, caller, target, testEmail)
}

func TestResetRejectsStaleEmail(t *testing.T) {
	service, actor, target := setup(t)
	var events auditEvents
	require.Equal(t, http.StatusConflict, postAction(t, service, actor, target, "reset-password",
		map[string]string{"expected_email": "old@example.test"}, &events))
	require.Empty(t, events)
	record, err := service.store.GetPassword(t.Context(), testEmail)
	require.NoError(t, err)
	require.NoError(t, bcrypt.CompareHashAndPassword(record.Hash, []byte("Previous1!")))
	require.Equal(t, http.StatusOK, postAction(t, service, actor, target, "reset-password",
		map[string]string{"expected_email": testEmail}, &events))
	require.Len(t, events, 1)
}

func TestResetExpiryReplacementAndRevocation(t *testing.T) {
	service, actor, target := setup(t)
	ctx := t.Context()
	first, err := service.issue(ctx, actor, target)
	require.NoError(t, err)
	second, err := service.issue(ctx, actor, target)
	require.NoError(t, err)
	require.NotEqual(t, first.TemporaryPassword, second.TemporaryPassword)
	var events auditEvents
	login := service.LoginHandler(http.NotFoundHandler(), &events)
	require.Equal(t, http.StatusNotFound, postLogin(login, first.TemporaryPassword, "", "").Code)
	require.Equal(t, http.StatusOK, postLogin(login, second.TemporaryPassword, "", "").Code)
	cutoff := second.ExpiresAt.Add(-lifetime).Unix()
	token := func(issued, signedIn int64) *jwt.Token {
		return &jwt.Token{Claims: jwt.MapClaims{"iat": float64(issued), "auth_time": float64(signedIn)}}
	}
	require.Error(t, service.CheckToken(ctx, target, token(cutoff, cutoff)))
	require.Error(t, service.CheckToken(ctx, target, token(cutoff+40, cutoff-10)))
	require.Error(t, service.CheckToken(ctx, target, token(cutoff+40, cutoff+39)))
	require.NoError(t, service.CheckToken(ctx, "external", token(cutoff, cutoff)))
	require.NoError(t, service.db.Model(&netstarPasswordReset{}).Where("user_id = ?", target).Update("expires_at", 1).Error)
	require.Equal(t, http.StatusBadRequest, postLogin(login, second.TemporaryPassword, "Example123!", "Example123!").Code)
	require.Error(t, service.CheckToken(ctx, target, token(cutoff+40, cutoff+39)))
	require.Empty(t, events)
	third, err := service.issue(ctx, actor, target)
	require.NoError(t, err)
	require.Equal(t, http.StatusSeeOther, postLogin(login, third.TemporaryPassword, "Example-New-1!", "Example-New-1!").Code)
	require.NoError(t, service.CheckToken(ctx, target, token(cutoff+40, cutoff+39)))
}

func TestConcurrentPasswordChangeConsumesResetOnce(t *testing.T) {
	service, actor, target := setup(t)
	ctx := t.Context()
	result, err := service.issue(ctx, actor, target)
	require.NoError(t, err)
	record, err := service.store.GetPassword(ctx, testEmail)
	require.NoError(t, err)
	var reset netstarPasswordReset
	require.NoError(t, service.db.Where("user_id = ?", target).Take(&reset).Error)
	start := make(chan struct{})
	outcomes := make(chan error, 2)
	for range 2 {
		go func() {
			<-start
			outcomes <- service.complete(ctx, record, reset, result.TemporaryPassword, "Example-New-1!")
		}()
	}
	close(start)
	first, second := <-outcomes, <-outcomes
	require.NotEqual(t, first == nil, second == nil, "only one request may consume the reset")
	updated, err := service.store.GetPassword(ctx, testEmail)
	require.NoError(t, err)
	require.NoError(t, bcrypt.CompareHashAndPassword(updated.Hash, []byte("Example-New-1!")))
	require.NoError(t, service.db.Where("user_id = ?", target).Take(&reset).Error)
	require.Empty(t, reset.Digest)
	require.Empty(t, reset.LockedDigest)
	require.Zero(t, reset.ExpiresAt)
	require.Positive(t, reset.RevokedAt)
}

func TestIndependentPasswordChangeInvalidatesTemporaryPassword(t *testing.T) {
	service, actor, target := setup(t)
	ctx := t.Context()
	result, err := service.issue(ctx, actor, target)
	require.NoError(t, err)
	newHash, err := bcrypt.GenerateFromPassword([]byte("Example-Local-1!"), bcrypt.MinCost)
	require.NoError(t, err)
	require.NoError(t, service.store.UpdatePassword(ctx, testEmail, func(record storage.Password) (storage.Password, error) {
		record.Hash = newHash
		return record, nil
	}))
	var events auditEvents
	handler := service.LoginHandler(http.NotFoundHandler(), &events)
	require.Equal(t, http.StatusNotFound, postLogin(handler, result.TemporaryPassword, "", "").Code)
	cutoff := result.ExpiresAt.Add(-lifetime).Unix()
	require.NoError(t, service.CheckToken(ctx, target, &jwt.Token{Claims: jwt.MapClaims{"iat": float64(cutoff + 10)}}))
	require.Error(t, service.CheckToken(ctx, target, &jwt.Token{Claims: jwt.MapClaims{"iat": float64(cutoff)}}))
	var reset netstarPasswordReset
	require.NoError(t, service.db.Where("user_id = ?", target).Take(&reset).Error)
	require.Empty(t, reset.Digest)
	require.Empty(t, reset.LockedDigest)
}

func TestInvalidLoginRequestDoesNotConsumeReset(t *testing.T) {
	service, actor, target := setup(t)
	ctx := t.Context()
	result, err := service.issue(ctx, actor, target)
	require.NoError(t, err)
	var events auditEvents
	handler := service.LoginHandler(http.NotFoundHandler(), &events)
	for _, state := range []storage.AuthRequest{
		{ID: "state", ConnectorID: "external", Expiry: time.Now().Add(time.Minute)},
		{ID: "state", ConnectorID: dex.LocalConnectorID, Expiry: time.Now().Add(-time.Minute)},
		{ID: "state", ConnectorID: dex.LocalConnectorID, Expiry: time.Now().Add(time.Minute), LoggedIn: true},
	} {
		require.NoError(t, service.store.UpdateAuthRequest(ctx, "state", func(storage.AuthRequest) (storage.AuthRequest, error) {
			return state, nil
		}))
		response := postLogin(handler, result.TemporaryPassword, "Example-New-1!", "Example-New-1!")
		require.Equal(t, http.StatusBadRequest, response.Code)
		require.NotContains(t, response.Body.String(), result.TemporaryPassword)
	}
	require.Empty(t, events)
	var reset netstarPasswordReset
	require.NoError(t, service.db.Where("user_id = ?", target).Take(&reset).Error)
	record, err := service.store.GetPassword(ctx, testEmail)
	require.NoError(t, err)
	require.True(t, reset.valid(result.TemporaryPassword, record))
}
