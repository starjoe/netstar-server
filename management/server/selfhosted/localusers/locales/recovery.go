package locales

type RecoveryText struct {
	Title, Email, Send, Code, Sent, Invalid, Done, Existing string
}

var recoveryForms = map[string]RecoveryText{
	"en": {
		"Recover your password", "Sign-in email", "Send a code", "One-time code",
		"If eligible, you will receive a code valid for 10 minutes. Check your inbox or contact your administrator.",
		"Check the code, email and new password. Contact your administrator if you cannot continue.",
		"Password changed. Return to the sign-in tab and sign in again. Your authenticator is unchanged.", "I have a code",
	},
	"zh": {
		"找回密码", "登录邮箱", "发送验证码", "一次性验证码",
		"如账号符合条件，你将收到一封邮件，验证码 10 分钟内有效。请检查收件箱或联系管理员。",
		"请核对验证码、邮箱和新密码。如仍无法继续，请联系管理员。",
		"密码已更新。请返回登录页重新登录。原身份验证器保持有效。", "已有验证码",
	},
	"zh-tw": {
		"找回密碼", "登入信箱", "傳送驗證碼", "一次性驗證碼",
		"若帳號符合條件，你將收到一封電子郵件，驗證碼 10 分鐘內有效。請檢查收件匣或聯絡管理員。",
		"請核對驗證碼、信箱和新密碼。如仍無法繼續，請聯絡管理員。",
		"密碼已更新。請返回登入頁重新登入。原驗證器仍然有效。", "已有驗證碼",
	},
	"de": {
		"Passwort wiederherstellen", "E-Mail zur Anmeldung", "Code senden", "Einmalcode",
		"Wenn das Konto berechtigt ist, erhalten Sie einen Code für 10 Minuten. Prüfen Sie Ihr Postfach oder kontaktieren Sie den Administrator.",
		"Prüfen Sie Code, E-Mail und neues Passwort. Wenden Sie sich bei Problemen an den Administrator.",
		"Passwort geändert. Melden Sie sich im ursprünglichen Tab erneut an. Der Authentifikator bleibt erhalten.", "Ich habe einen Code",
	},
	"es": {
		"Recuperar contraseña", "Correo de inicio de sesión", "Enviar código", "Código de un solo uso",
		"Si la cuenta cumple los requisitos, recibirá un código válido durante 10 minutos. Revise su correo o contacte al administrador.",
		"Revise el código, correo y nueva contraseña. Si el problema persiste, contacte al administrador.",
		"Contraseña actualizada. Vuelva a la pestaña de inicio de sesión. El autenticador no ha cambiado.", "Ya tengo un código",
	},
	"fr": {
		"Récupérer le mot de passe", "Adresse de connexion", "Envoyer un code", "Code à usage unique",
		"Si le compte est éligible, vous recevrez un code valable 10 minutes. Consultez vos messages ou contactez votre administrateur.",
		"Vérifiez le code, l’adresse et le nouveau mot de passe. Si nécessaire, contactez votre administrateur.",
		"Mot de passe modifié. Reconnectez-vous dans l’onglet de connexion. L’authentificateur est inchangé.", "J’ai un code",
	},
	"pt": {
		"Recuperar senha", "E-mail de acesso", "Enviar código", "Código de uso único",
		"Se a conta for elegível, você receberá um código válido por 10 minutos. Verifique seu e-mail ou fale com o administrador.",
		"Confira o código, e-mail e nova senha. Se necessário, fale com o administrador.",
		"Senha alterada. Volte à aba de login e entre novamente. O autenticador foi mantido.", "Já tenho um código",
	},
	"ja": {
		"パスワードの再設定", "ログイン用メールアドレス", "コードを送信", "確認コード",
		"対象のアカウントには有効期限が 10 分のコードを送信します。メールを確認するか、管理者にご連絡ください。",
		"コード、メールアドレス、新しいパスワードをご確認ください。問題が続く場合は管理者にご連絡ください。",
		"パスワードを変更しました。ログイン画面に戻って再度ログインしてください。認証アプリは引き続き使えます。", "コードをお持ちの方",
	},
	"ko": {
		"비밀번호 찾기", "로그인 이메일", "코드 전송", "일회용 코드",
		"대상 계정에는 10분 동안 유효한 코드를 보냅니다. 메일함을 확인하거나 관리자에게 문의하세요.",
		"코드, 이메일, 새 비밀번호를 확인하세요. 문제가 계속되면 관리자에게 문의하세요.",
		"비밀번호를 변경했습니다. 로그인 탭으로 돌아가 다시 로그인하세요. 기존 인증기는 그대로 사용합니다.", "이미 코드가 있습니다",
	},
}

func Recovery(header string) RecoveryText {
	return recoveryForms[language(header)]
}
