package entity

import (
	"regexp"
	"time"
)

// whatsAppUserID é o formato que a Meta documenta para o id de usuário do
// WhatsApp (BSUID): país em duas letras, ponto e até 128 alfanuméricos, com
// "ENT." no meio quando é o id do portfólio pai.
var whatsAppUserID = regexp.MustCompile(`^[A-Z]{2}\.(ENT\.)?[A-Za-z0-9]{1,128}$`)

// IsWhatsAppUserID diz se o identificador é um BSUID e não um telefone. A Meta
// omite o telefone de quem usa nome de usuário, e o BSUID fica no lugar: serve
// para reconhecer a pessoa e para responder, mas nunca pode ser tratado como
// número (tirar o que não é dígito o transforma em um telefone falso).
func IsWhatsAppUserID(identifier string) bool {
	return whatsAppUserID.MatchString(identifier)
}

// PhoneSharedKey marca, na metadata da identidade, o telefone em disputa: já chegou
// com o BSUID de outro contato, ou um aviso de troca disse que mudou de dono. O valor
// é a data da mensagem mais recente que mostrou isso (FormatPhoneSharedAt).
const PhoneSharedKey = "phone_shared_at"

// phoneSharedLayout tem largura fixa, para a data mais recente ser também a maior
// como texto, e microssegundos, que é o que o PostgreSQL guarda nas mensagens.
const phoneSharedLayout = "2006-01-02T15:04:05.000000Z"

// FormatPhoneSharedAt escreve a data no formato de PhoneSharedKey.
func FormatPhoneSharedAt(at time.Time) string {
	return at.UTC().Format(phoneSharedLayout)
}

// PhoneSharedAt devolve quando o telefone entrou em disputa; shared é falso se não
// está. Data ilegível conta como agora, que é o lado seguro.
func (i *ContactIdentity) PhoneSharedAt() (at time.Time, shared bool) {
	value := i.Metadata[PhoneSharedKey]
	if value == "" {
		return time.Time{}, false
	}
	at, err := time.Parse(phoneSharedLayout, value)
	if err != nil {
		return time.Now(), true
	}
	return at, true
}
