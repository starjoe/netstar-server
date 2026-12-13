package localusers

import (
	"context"
	"html/template"
	"net/http"
	"strings"
	"time"

	"github.com/netbirdio/dex/storage"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/netbirdio/netbird/idp/dex"
	"github.com/netbirdio/netbird/idp/dex/web"
	"github.com/netbirdio/netbird/management/server"
	"github.com/netbirdio/netbird/management/server/activity"
	"github.com/netbirdio/netbird/management/server/selfhosted/localusers/locales"
	"github.com/netbirdio/netbird/management/server/types"
)

var resetPage = template.Must(template.New("reset").Funcs(template.FuncMap{
	"issuer": func() string { return "NetStar" },
	"url":    func(_, asset string) string { return "/oauth2/" + asset },
}).ParseFS(web.FS(), "templates/header.html", "templates/local_reset.html", "templates/local_recovery.html", "templates/footer.html"))

// LoginHandler handles temporary passwords before Dex authenticates the user.
func (service *Service) LoginHandler(next http.Handler, audit auditLog) http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/oauth2/local/recovery" && service.recovery != nil {
			service.recoveryPage(writer, request, audit)
			return
		}
		if request.Method != http.MethodPost || request.URL.Path != "/oauth2/auth/local/login" {
			next.ServeHTTP(writer, request)
			return
		}
		request.Body = http.MaxBytesReader(writer, request.Body, 16<<10)
		if err := request.ParseForm(); err != nil {
			http.Error(writer, "Invalid sign-in request", http.StatusBadRequest)
			return
		}
		temporary := request.PostForm.Get("password")
		submitting := request.PostForm.Get("netstar_reset") == "1"
		if !strings.HasPrefix(temporary, temporaryPrefix) && !submitting {
			next.ServeHTTP(writer, request)
			return
		}
		ctx := request.Context()
		record, reset, valid := service.challenge(ctx, request, temporary)
		if !valid {
			if submitting {
				http.Error(writer, "Invalid or expired password reset. Sign in again.", http.StatusBadRequest)
				return
			}
			next.ServeHTTP(writer, request)
			return
		}
		writer.Header().Set("Cache-Control", "no-store")
		writer.Header().Set("Referrer-Policy", "no-referrer")
		writer.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; img-src 'self' data:; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")
		password := request.PostForm.Get("new_password")
		if submitting && validReplacement(password, request.PostForm.Get("confirm_password"), temporary) {
			if err := service.complete(ctx, record, reset, temporary, password); err != nil {
				http.Error(writer, "Password reset unavailable. Sign in again.", http.StatusConflict)
				return
			}
			audit.StoreEvent(ctx, reset.UserID, reset.UserID, reset.AccountID, activity.UserPasswordChanged, nil)
			http.Redirect(writer, request, request.URL.Path+"?"+request.URL.Query().Encode(), http.StatusSeeOther)
			return
		}
		writer.Header().Set("Content-Type", "text/html; charset=utf-8")
		data := map[string]any{
			"ReqPath": request.URL.Path, "Email": record.Email, "Invalid": submitting,
			"Text": locales.Reset(request.Header.Get("Accept-Language"), service.minLength), "Minimum": service.minLength,
		}
		if err := resetPage.ExecuteTemplate(writer, "local_reset.html", data); err != nil {
			http.Error(writer, "Unable to show password reset", http.StatusInternalServerError)
		}
	})
}

func validReplacement(password, confirmation, temporary string) bool {
	return password == confirmation && password != temporary && server.ValidatePassword(password) == nil
}

func (service *Service) challenge(ctx context.Context, request *http.Request, temporary string) (storage.Password, netstarPasswordReset, bool) {
	var reset netstarPasswordReset
	state, err := service.store.GetAuthRequest(ctx, request.URL.Query().Get("state"))
	if err != nil || state.LoggedIn || state.ConnectorID != dex.LocalConnectorID || !state.Expiry.After(time.Now()) {
		return storage.Password{}, reset, false
	}
	record, err := service.store.GetPassword(ctx, request.PostForm.Get("login"))
	if err != nil {
		return storage.Password{}, reset, false
	}
	subject := dex.EncodeDexUserID(record.UserID, dex.LocalConnectorID)
	err = service.db.WithContext(ctx).Where("user_id = ?", subject).Find(&reset).Error
	return record, reset, err == nil && reset.valid(temporary, record)
}

func (service *Service) complete(ctx context.Context, record storage.Password, reset netstarPasswordReset, temporary, password string) error {
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	return service.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		user, err := activeUser(tx.Clauses(clause.Locking{Strength: "UPDATE"}), reset.AccountID, reset.UserID)
		if err != nil || user.Role != types.UserRoleUser || !reset.valid(temporary, record) {
			return errDenied
		}
		if err := consumeReset(tx.Where("expires_at > ?", time.Now().Unix()), reset); err != nil {
			return err
		}
		return service.replace(ctx, record, hash)
	})
}
