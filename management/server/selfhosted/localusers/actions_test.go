package localusers

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/gorilla/mux"
	"github.com/netbirdio/dex/storage"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"

	"github.com/netbirdio/netbird/idp/dex"
	"github.com/netbirdio/netbird/management/server"
	"github.com/netbirdio/netbird/management/server/activity"
	nbcontext "github.com/netbirdio/netbird/management/server/context"
	"github.com/netbirdio/netbird/management/server/idp"
	"github.com/netbirdio/netbird/management/server/types"
	"github.com/netbirdio/netbird/shared/auth"
)

const ownerConfirmation = "Test-Owner-4!"

func localOwner(t *testing.T) (*Service, auth.UserAuth, string) {
	t.Helper()
	ctx := t.Context()
	service, owner, target := setup(t)
	config := dex.Storage{Type: "sqlite3", Config: map[string]any{"file": ":memory:"}}
	store, err := config.OpenStorage(slog.New(slog.NewTextHandler(io.Discard, nil)))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, store.Close()) })
	member, err := service.store.GetPassword(ctx, testEmail)
	require.NoError(t, err)
	member.Username = "Local Member"
	require.NoError(t, store.CreatePassword(ctx, member))
	service, err = New(service.db, store, base64.StdEncoding.EncodeToString(make([]byte, 32)))
	require.NoError(t, err)
	hash, err := bcrypt.GenerateFromPassword([]byte(ownerConfirmation), bcrypt.MinCost)
	require.NoError(t, err)
	require.NoError(t, store.CreatePassword(ctx, storage.Password{Email: "owner@example.test", UserID: "owner", Username: "Owner", Hash: hash}))
	owner.UserId = dex.EncodeDexUserID("owner", dex.LocalConnectorID)
	require.NoError(t, service.db.Create(&types.User{Id: owner.UserId, AccountID: owner.AccountId, Role: types.UserRoleOwner}).Error)
	profile := types.User{Name: member.Username, Email: member.Email}
	require.NoError(t, profile.EncryptSensitiveData(service.encrypt))
	require.NoError(t, service.db.Model(&types.User{}).Where("id = ?", target).Updates(map[string]any{"name": profile.Name, "email": profile.Email}).Error)
	require.NoError(t, service.db.AutoMigrate(&types.UserInviteRecord{}))
	require.NoError(t, service.db.Exec("CREATE TABLE accounts (id TEXT PRIMARY KEY, settings_local_mfa_enabled BOOLEAN)").Error)
	require.NoError(t, service.db.Exec("INSERT INTO accounts VALUES (?, ?)", owner.AccountId, true).Error)
	for _, clientID := range []string{idp.StaticClientDashboard, idp.StaticClientCLI} {
		require.NoError(t, store.CreateClient(ctx, storage.Client{ID: clientID, MFAChain: []string{idp.DefaultTOTPAuthenticatorID}}))
	}
	return service, owner, target
}

func postAction(t *testing.T, service *Service, actor auth.UserAuth, target, action string, input any, events *auditEvents) int {
	t.Helper()
	router := mux.NewRouter()
	service.Register(router, grants(true), events)
	body, err := json.Marshal(input)
	require.NoError(t, err)
	request := httptest.NewRequest(http.MethodPost, "/selfhost/users/"+target+"/"+action, bytes.NewReader(body))
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, nbcontext.SetUserAuthInRequest(request, actor))
	require.Contains(t, recorder.Header().Get("Cache-Control"), "no-store")
	require.NotContains(t, recorder.Body.String(), ownerConfirmation)
	return recorder.Code
}

func TestLocalProfile(t *testing.T) {
	service, owner, target := localOwner(t)
	ctx := t.Context()
	var events auditEvents
	input := memberAction{ExpectedEmail: testEmail, ExpectedName: "Local Member", Name: "Updated", Email: "Updated@example.test"}
	post := func() int { return postAction(t, service, owner, target, "profile", input, &events) }
	require.Equal(t, 403, post())
	input.Password = ownerConfirmation
	input.Email = "owner@example.test"
	require.Equal(t, 409, post())
	input.Email = "invalid"
	require.Equal(t, 400, post())
	input.Email = "Updated@example.test"
	invite := types.UserInviteRecord{ID: "pending", AccountID: owner.AccountId, Email: input.Email}
	require.NoError(t, invite.EncryptSensitiveData(service.encrypt))
	require.NoError(t, service.db.Create(&invite).Error)
	require.Equal(t, 409, post())
	require.NoError(t, service.db.Delete(&invite).Error)
	require.Empty(t, events)
	require.Equal(t, 200, post())
	require.Equal(t, 409, post())
	_, err := service.store.GetPassword(ctx, testEmail)
	require.ErrorIs(t, err, storage.ErrNotFound)
	record, err := service.store.GetPassword(ctx, "updated@example.test")
	require.NoError(t, err)
	require.Equal(t, "person", record.UserID)
	require.Equal(t, "Updated", record.Username)
	require.NotNil(t, record.EmailVerified)
	require.False(t, *record.EmailVerified)
	require.NoError(t, bcrypt.CompareHashAndPassword(record.Hash, []byte("Previous1!")))
	var user types.User
	require.NoError(t, service.db.Take(&user, "id = ?", target).Error)
	require.NotEqual(t, record.Email, user.Email)
	require.NoError(t, user.DecryptSensitiveData(service.encrypt))
	require.Equal(t, record.Email, user.Email)
	require.Equal(t, record.Username, user.Name)
	require.Len(t, events, 1)
	require.Equal(t, activity.LocalProfileUpdated, events[0].Activity)
	require.Nil(t, events[0].Meta)
	require.Error(t, service.CheckToken(ctx, target, &jwt.Token{Claims: jwt.MapClaims{"iat": float64(1)}}))
	admin := auth.UserAuth{UserId: "admin", AccountId: owner.AccountId}
	input = memberAction{ExpectedEmail: record.Email, ExpectedName: record.Username, Name: "New name", Email: testEmail}
	require.Equal(t, 403, postAction(t, service, admin, target, "profile", input, &events))
	input.Email = record.Email
	require.Equal(t, 200, postAction(t, service, admin, target, "profile", input, &events))
}

func TestLocalAuthenticatorReset(t *testing.T) {
	service, owner, target := localOwner(t)
	ctx := t.Context()
	var events auditEvents
	input := memberAction{ExpectedEmail: testEmail, Password: ownerConfirmation}
	post := func() int { return postAction(t, service, owner, target, "reset-mfa", input, &events) }
	flags := map[string]any{}
	service.Capabilities(ctx, owner, grants(true), flags)
	for _, flag := range []string{"local_password_reset", "local_profile_edit", "local_email_edit", "local_mfa_reset", "local_session_revoke"} {
		require.Equal(t, true, flags[flag])
	}
	require.Equal(t, 409, post())
	require.NoError(t, service.store.CreateUserIdentity(ctx, storage.UserIdentity{
		UserID: "person", ConnectorID: dex.LocalConnectorID,
		MFASecrets: map[string]*storage.MFASecret{idp.DefaultTOTPAuthenticatorID: {Confirmed: true}, "other": {Confirmed: true}},
		Consents:   map[string][]string{"app": {"profile"}},
	}))
	input.Password = "incorrect"
	require.Equal(t, 403, post())
	input.Password = ownerConfirmation
	require.NoError(t, service.db.Exec("UPDATE accounts SET settings_local_mfa_enabled = ?", false).Error)
	require.Equal(t, 403, post())
	require.NoError(t, service.db.Exec("UPDATE accounts SET settings_local_mfa_enabled = ?", true).Error)
	require.Empty(t, events)
	require.Equal(t, 200, post())
	identity, err := service.store.GetUserIdentity(ctx, "person", dex.LocalConnectorID)
	require.NoError(t, err)
	require.NotContains(t, identity.MFASecrets, idp.DefaultTOTPAuthenticatorID)
	require.True(t, identity.MFASecrets["other"].Confirmed)
	require.Equal(t, []string{"profile"}, identity.Consents["app"])
	require.Equal(t, activity.LocalMFAReset, events[0].Activity)
	require.Nil(t, events[0].Meta)
	require.Equal(t, 409, post())
	require.Equal(t, 429, post())
}

func TestLocalActionsDenyInvalidTargets(t *testing.T) {
	service, admin, target := setup(t)
	var events auditEvents
	input := memberAction{ExpectedEmail: testEmail}
	for _, action := range []string{"profile", "reset-mfa", "revoke-sessions"} {
		for _, actor := range []auth.UserAuth{
			{UserId: admin.UserId, AccountId: "elsewhere"}, {UserId: target, AccountId: admin.AccountId},
			{UserId: admin.UserId, AccountId: admin.AccountId, IsPAT: true},
			{UserId: admin.UserId, AccountId: admin.AccountId, IsChild: true},
		} {
			require.Equal(t, 403, postAction(t, service, actor, target, action, input, &events))
		}
		require.Equal(t, 403, postAction(t, service, admin, "external", action, input, &events))
		require.Equal(t, 400, postAction(t, service, admin, target, action, map[string]string{"role": "owner"}, &events))
	}
	require.Empty(t, events)
	reset, err := service.issue(t.Context(), admin, target)
	require.NoError(t, err)
	require.Equal(t, 200, postAction(t, service, admin, target, "revoke-sessions", input, &events))
	require.Equal(t, activity.LocalSessionsRevoked, events[0].Activity)
	login := service.LoginHandler(http.NotFoundHandler(), &events)
	require.Equal(t, 200, postLogin(login, reset.TemporaryPassword, "", "").Code)
	require.Error(t, service.CheckToken(t.Context(), target, &jwt.Token{Claims: jwt.MapClaims{"iat": float64(time.Now().Unix() + 5)}}))
}

func failSessionCommit(t *testing.T, service *Service) {
	t.Helper()
	require.NoError(t, service.db.Exec("PRAGMA foreign_keys = ON").Error)
	require.NoError(t, service.db.Exec(`CREATE TABLE commit_guard (
		id TEXT REFERENCES accounts(id) DEFERRABLE INITIALLY DEFERRED
	)`).Error)
	require.NoError(t, service.db.Exec(`CREATE TRIGGER fail_commit AFTER INSERT ON netstar_password_resets
		BEGIN INSERT INTO commit_guard VALUES ('missing'); END`).Error)
}

func TestFailedManagementCommitRestoresLogin(t *testing.T) {
	service, owner, target := localOwner(t)
	ctx := t.Context()
	failSessionCommit(t, service)
	require.NoError(t, service.store.CreateUserIdentity(ctx, storage.UserIdentity{
		UserID: "person", ConnectorID: dex.LocalConnectorID,
		MFASecrets: map[string]*storage.MFASecret{idp.DefaultTOTPAuthenticatorID: {Confirmed: true}},
	}))
	input := memberAction{ExpectedEmail: testEmail, Password: ownerConfirmation, ExpectedName: "Local Member", Name: "Other", Email: "replacement@example.test"}
	require.ErrorContains(t, service.applyAction(ctx, owner, target, activity.LocalProfileUpdated, input), "FOREIGN KEY")
	record, err := service.store.GetPassword(ctx, testEmail)
	require.NoError(t, err)
	require.Equal(t, input.ExpectedName, record.Username)
	_, err = service.store.GetPassword(ctx, input.Email)
	require.ErrorIs(t, err, storage.ErrNotFound)
	require.ErrorContains(t, service.applyAction(ctx, owner, target, activity.LocalMFAReset, input), "FOREIGN KEY")
	identity, err := service.store.GetUserIdentity(ctx, "person", dex.LocalConnectorID)
	require.NoError(t, err)
	require.NotNil(t, identity.MFASecrets[idp.DefaultTOTPAuthenticatorID])
	require.True(t, identity.MFASecrets[idp.DefaultTOTPAuthenticatorID].Confirmed)
}

func TestLocalPasswordPolicy(t *testing.T) {
	service, actor, target := setup(t)
	for _, duration := range []string{"invalid", "1m", "61m", "5m0.1s"} {
		t.Setenv(lifetimeEnv, duration)
		_, err := New(service.db, service.store, "")
		require.Error(t, err)
	}
	t.Setenv(lifetimeEnv, "12m")
	for _, minimum := range []string{"0", "7", "65", "invalid"} {
		t.Setenv("NB_SELFHOST_PASSWORD_MIN_LENGTH", minimum)
		_, err := New(service.db, service.store, "")
		require.Error(t, err)
	}
	t.Setenv("NB_SELFHOST_PASSWORD_MIN_LENGTH", "12")
	service, err := New(service.db, service.store, "")
	require.NoError(t, err)
	reset, err := service.issue(t.Context(), actor, target)
	require.NoError(t, err)
	require.WithinDuration(t, time.Now().Add(12*time.Minute), reset.ExpiresAt, 2*time.Second)
	require.Error(t, server.ValidatePassword("短密码1234A!"))
	require.Error(t, server.ValidatePassword(strings.Repeat("字", 24)+"1A!"))
	require.NoError(t, server.ValidatePassword("Local-Example-12!"))
	var events auditEvents
	form := postLogin(service.LoginHandler(http.NotFoundHandler(), &events), reset.TemporaryPassword, "TooShort1!", "TooShort1!")
	require.Contains(t, form.Body.String(), `minlength="12"`)
	require.Contains(t, form.Body.String(), "至少 12 个字符")
	require.Contains(t, form.Body.String(), `role="alert"`)
}
