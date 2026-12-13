package locales

import (
	"fmt"
	"strings"
)

type FormText struct {
	Title, Guidance, Temporary, New, Confirm, Submit, Invalid string
}

var forms = map[string]FormText{
	"en":    {"Set a new password", "Use at least %d characters (up to 72 bytes) with an uppercase letter, a number and a symbol. Sign in again after saving.", "Re-enter temporary password", "New password", "Confirm new password", "Save password", "Check the requirements and enter the same new password twice."},
	"zh":    {"设置新密码", "至少 %d 个字符，最多 72 字节，包含大写字母、数字和特殊字符。保存后请用新密码重新登录。", "再次输入临时密码", "新密码", "确认新密码", "保存密码", "请检查密码要求，确保两次输入相同且与临时密码不同。"},
	"zh-tw": {"設定新密碼", "至少 %d 個字元，最多 72 位元組，包含大寫字母、數字和特殊字元。儲存後請用新密碼重新登入。", "再次輸入臨時密碼", "新密碼", "確認新密碼", "儲存密碼", "請檢查密碼要求，確保兩次輸入相同且與臨時密碼不同。"},
	"de":    {"Neues Passwort festlegen", "Mindestens %d Zeichen (max. 72 Bytes) mit Großbuchstaben, Zahl und Sonderzeichen. Danach erneut anmelden.", "Temporäres Passwort erneut eingeben", "Neues Passwort", "Neues Passwort bestätigen", "Passwort speichern", "Prüfe die Anforderungen und die Bestätigung."},
	"es":    {"Establecer contraseña", "Usa al menos %d caracteres (máximo 72 bytes), una mayúscula, un número y un símbolo. Vuelve a iniciar sesión al guardar.", "Repite la contraseña temporal", "Nueva contraseña", "Confirma la contraseña", "Guardar contraseña", "Comprueba los requisitos y repite la nueva contraseña."},
	"fr":    {"Nouveau mot de passe", "Au moins %d caractères (72 octets maximum) dont une majuscule, un chiffre et un symbole. Reconnectez-vous après enregistrement.", "Répétez le mot de passe temporaire", "Nouveau mot de passe", "Confirmez le mot de passe", "Enregistrer", "Vérifiez les critères et la confirmation du mot de passe."},
	"pt":    {"Definir nova senha", "Use ao menos %d caracteres (máximo de 72 bytes), uma letra maiúscula, um número e um símbolo. Entre novamente após salvar.", "Repita a senha temporária", "Nova senha", "Confirme a nova senha", "Salvar senha", "Verifique os requisitos e a confirmação da senha."},
	"ja":    {"新しいパスワードを設定", "大文字、数字、記号を含む%d文字以上、72バイト以内にしてください。保存後に再度ログインしてください。", "仮パスワードを再入力", "新しいパスワード", "新しいパスワードの確認", "保存", "要件と確認用パスワードを確認してください。"},
	"ko":    {"새 비밀번호 설정", "대문자, 숫자, 기호를 포함해 %d자 이상, 72바이트 이하로 입력하세요. 저장 후 다시 로그인하세요.", "임시 비밀번호 다시 입력", "새 비밀번호", "새 비밀번호 확인", "저장", "비밀번호 요구 사항과 확인 값을 확인하세요."},
}

func language(header string) string {
	first, _, _ := strings.Cut(strings.ToLower(header), ",")
	if strings.HasPrefix(first, "zh-tw") || strings.HasPrefix(first, "zh-hant") || strings.HasPrefix(first, "zh-hk") {
		return "zh-tw"
	}
	if len(first) >= 2 {
		if _, ok := forms[first[:2]]; ok {
			return first[:2]
		}
	}
	return "en"
}

func Reset(header string, minimum int) FormText {
	text := forms[language(header)]
	text.Guidance = fmt.Sprintf(text.Guidance, minimum)
	return text
}
