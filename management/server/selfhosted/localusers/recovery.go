package localusers

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/netbirdio/dex/storage"
	log "github.com/sirupsen/logrus"
	"golang.org/x/crypto/bcrypt"
	"golang.org/x/time/rate"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/netbirdio/netbird/idp/dex"
	"github.com/netbirdio/netbird/management/server"
	"github.com/netbirdio/netbird/management/server/activity"
	"github.com/netbirdio/netbird/management/server/idp"
	"github.com/netbirdio/netbird/management/server/selfhosted/localusers/locales"
	"github.com/netbirdio/netbird/management/server/types"
)

type recoveryCode struct {
	digest    [sha256.Size]byte
	password  [sha256.Size]byte
	account   string
	expires   time.Time
	remaining int
}

type emailRecovery struct {
	mu         sync.Mutex
	recipients map[string]string
	codes      map[string]recoveryCode
	retry      map[string]time.Time
	deliver    func(context.Context, string, string) error
	sending    chan struct{}
	requests   *rate.Limiter
	checks     *rate.Limiter
}

func newEmailRecovery() (*emailRecovery, error) {
	if os.Getenv(idp.LocalRecoveryEnv) != "true" {
		return nil, errors.New("NB_SELFHOST_EMAIL_RECOVERY must be true or false")
	}
	settings, err := recoveryMailSettings()
	if err != nil {
		return nil, err
	}
	var approved map[string]string
	if err := json.Unmarshal([]byte(os.Getenv("NB_SELFHOST_RECOVERY_USERS")), &approved); err != nil || len(approved) == 0 {
		return nil, errors.New("email recovery requires NB_SELFHOST_RECOVERY_USERS with local user IDs and verified addresses")
	}
	recipients := make(map[string]string, len(approved))
	for subject, address := range approved {
		email := strings.ToLower(address)
		userID, connector, err := dex.DecodeDexUserID(subject)
		if err != nil || userID == "" || connector != dex.LocalConnectorID || dex.EncodeDexUserID(userID, connector) != subject ||
			!validMailbox(email) || recipients[email] != "" {
			return nil, errors.New("invalid or duplicate recovery recipient")
		}
		recipients[email] = subject
	}
	return &emailRecovery{
		recipients: recipients,
		codes:      make(map[string]recoveryCode),
		retry:      make(map[string]time.Time),
		deliver:    settings.send,
		sending:    make(chan struct{}, 4),
		requests:   rate.NewLimiter(rate.Every(6*time.Second), 10),
		checks:     rate.NewLimiter(rate.Every(time.Second), 30),
	}, nil
}

func (service *Service) recoveryPage(writer http.ResponseWriter, request *http.Request, audit auditLog) {
	writer.Header().Set("Cache-Control", "private, no-store")
	writer.Header().Set("Referrer-Policy", "no-referrer")
	writer.Header().Set("X-Content-Type-Options", "nosniff")
	writer.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; img-src 'self' data:; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")
	if request.Method != http.MethodGet && request.Method != http.MethodPost {
		writer.Header().Set("Allow", "GET, POST")
		http.Error(writer, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if request.URL.RawQuery != "" || http.NewCrossOriginProtection().Check(request) != nil {
		http.Error(writer, "Invalid request", http.StatusForbidden)
		return
	}
	step := "start"
	if request.Method == http.MethodPost {
		request.Body = http.MaxBytesReader(writer, request.Body, 4096)
		if request.ParseForm() != nil {
			http.Error(writer, "Invalid form", http.StatusBadRequest)
			return
		}
		email := strings.ToLower(strings.TrimSpace(request.PostForm.Get("email")))
		switch request.PostForm.Get("action") {
		case "send":
			service.requestRecovery(email, audit)
			step = "sent"
		case "existing":
			step = "verify"
		case "verify":
			step = "invalid"
			password := request.PostForm.Get("new_password")
			if password == request.PostForm.Get("confirm_password") &&
				service.recoverPassword(request.Context(), email, strings.TrimSpace(request.PostForm.Get("code")), password, audit) == nil {
				step = "done"
			}
		default:
			http.Error(writer, "Invalid form", http.StatusBadRequest)
			return
		}
	}
	writer.Header().Set("Content-Type", "text/html; charset=utf-8")
	language := request.Header.Get("Accept-Language")
	data := map[string]any{
		"ReqPath": request.URL.Path, "Step": step, "Minimum": service.minLength,
		"Text": locales.Reset(language, service.minLength), "Recovery": locales.Recovery(language),
	}
	if err := resetPage.ExecuteTemplate(writer, "local_recovery.html", data); err != nil {
		http.Error(writer, "Unable to display recovery form", http.StatusInternalServerError)
	}
}

func (service *Service) requestRecovery(email string, audit auditLog) {
	recovery := service.recovery
	if !recovery.requests.Allow() {
		return
	}
	select {
	case recovery.sending <- struct{}{}:
	default:
		return
	}
	go func() {
		defer func() { <-recovery.sending }()
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		service.sendRecovery(ctx, email, audit)
	}()
}

func (service *Service) sendRecovery(ctx context.Context, email string, audit auditLog) {
	recovery := service.recovery
	subject := recovery.recipients[email]
	if subject == "" {
		return
	}
	recovery.mu.Lock()
	now := time.Now()
	if now.Before(recovery.retry[email]) || now.Before(recovery.codes[email].expires) {
		recovery.mu.Unlock()
		return
	}
	recovery.retry[email] = now.Add(time.Minute)
	recovery.mu.Unlock()

	record, err := service.store.GetPassword(ctx, email)
	if err != nil || dex.EncodeDexUserID(record.UserID, dex.LocalConnectorID) != subject {
		return
	}
	var user types.User
	if err := service.db.WithContext(ctx).Select("account_id").Where("id = ?", subject).Take(&user).Error; err != nil {
		return
	}
	if err := service.recoveryEligible(service.db.WithContext(ctx), user.AccountID, subject, email); err != nil {
		return
	}
	plain := rand.Text()
	code := recoveryCode{
		digest: sha256.Sum256([]byte(plain)), password: sha256.Sum256(record.Hash),
		account: user.AccountID, expires: now.Add(10 * time.Minute), remaining: 5,
	}
	if err := recovery.deliver(ctx, email, plain); err != nil {
		log.Warn("Local recovery email delivery failed")
		return
	}
	recovery.mu.Lock()
	recovery.codes[email] = code
	recovery.retry[email] = code.expires
	recovery.mu.Unlock()
	audit.StoreEvent(ctx, activity.SystemInitiator, subject, code.account, activity.LocalRecoverySent, nil)
}

func (service *Service) recoveryEligible(db *gorm.DB, account, subject, email string) error {
	user, err := activeUser(db.Session(&gorm.Session{}), account, subject)
	if err != nil || user.Role != types.UserRoleUser {
		return errDenied
	}
	var profile types.User
	if err := db.Session(&gorm.Session{}).Select("email").Where("id = ? AND account_id = ?", subject, account).Take(&profile).Error; err != nil {
		return err
	}
	if err := profile.DecryptSensitiveData(service.encrypt); err != nil || !strings.EqualFold(profile.Email, email) {
		return errDenied
	}
	var pending netstarPasswordReset
	if err := db.Session(&gorm.Session{}).Where("user_id = ?", subject).Find(&pending).Error; err != nil || pending.ExpiresAt != 0 {
		return errDenied
	}
	return nil
}

func (recovery *emailRecovery) consume(email, plain string) (recoveryCode, bool) {
	recovery.mu.Lock()
	defer recovery.mu.Unlock()
	code, ok := recovery.codes[email]
	if !ok || !time.Now().Before(code.expires) || code.remaining < 1 {
		delete(recovery.codes, email)
		return recoveryCode{}, false
	}
	digest := sha256.Sum256([]byte(plain))
	if subtle.ConstantTimeCompare(code.digest[:], digest[:]) != 1 {
		code.remaining--
		recovery.codes[email] = code
		return recoveryCode{}, false
	}
	delete(recovery.codes, email)
	return code, true
}

func (service *Service) recoverPassword(ctx context.Context, email, plain, password string, audit auditLog) error {
	recovery := service.recovery
	if !recovery.checks.Allow() {
		return errThrottle
	}
	if server.ValidatePassword(password) != nil {
		return errInvalid
	}
	code, ok := recovery.consume(email, plain)
	if !ok {
		return errDenied
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	subject := recovery.recipients[email]
	var changed storage.Password
	err = service.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := service.recoveryEligible(tx.Clauses(clause.Locking{Strength: "UPDATE"}), code.account, subject, email); err != nil {
			return err
		}
		record, err := service.store.GetPassword(ctx, email)
		if err != nil || dex.EncodeDexUserID(record.UserID, dex.LocalConnectorID) != subject || sha256.Sum256(record.Hash) != code.password {
			return errDenied
		}
		if bcrypt.CompareHashAndPassword(record.Hash, []byte(password)) == nil || !time.Now().Before(code.expires) {
			return errDenied
		}
		if err := service.endSessions(ctx, tx, code.account, subject, record); err != nil {
			return err
		}
		if err := service.replace(ctx, record, hash); err != nil {
			return err
		}
		changed = record
		return nil
	})
	if err != nil {
		if changed.UserID != "" {
			original := changed.Hash
			changed.Hash = hash
			restore, stop := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer stop()
			return errors.Join(err, service.replace(restore, changed, original))
		}
		return err
	}
	audit.StoreEvent(ctx, subject, subject, code.account, activity.LocalPasswordRecovered, nil)
	return nil
}
