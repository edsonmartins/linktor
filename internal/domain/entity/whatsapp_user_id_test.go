package entity

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestIsWhatsAppUserID(t *testing.T) {
	for identifier, want := range map[string]bool{
		"BR.13491208655302741918":      true,
		"US.ENT.11815799212886844830":  true,
		"5511999990000":                false,
		"+5511999990000":               false,
		"BR.":                          false,
		"br.13491208655302741918":      false,
		"BR.maria@exemplo.com":         false,
		"123456789@lid":                false,
		"wamid.HBgNNTUxMTk5OTk5MDAwMA": false,
		"":                             false,
	} {
		assert.Equal(t, want, IsWhatsAppUserID(identifier), identifier)
	}
}

// Sem mensagem recente para dizer o endereço, vale o telefone, a menos que o
// BSUID tenha chegado depois dele e sem telefone junto: aí o número pode já não
// ser da pessoa.
func TestGetIdentityByChannel_PhoneOrWhatsAppUserID(t *testing.T) {
	const phone, userID = "5511999990000", "BR.13491208655302741918"
	old, recent := time.Now().Add(-time.Hour), time.Now()
	identity := func(identifier string, at time.Time, metadata map[string]string) *ContactIdentity {
		return &ContactIdentity{ChannelType: "whatsapp_official", Identifier: identifier, CreatedAt: at, Metadata: metadata}
	}
	withPhone := map[string]string{"phone": phone}

	for name, tc := range map[string]struct {
		identities []*ContactIdentity
		want       string
	}{
		"vieram juntos":                 {[]*ContactIdentity{identity(phone, old, withPhone), identity(userID, recent, withPhone)}, phone},
		"vieram juntos, ordem trocada":  {[]*ContactIdentity{identity(userID, recent, withPhone), identity(phone, old, withPhone)}, phone},
		"telefone apareceu depois":      {[]*ContactIdentity{identity(userID, old, nil), identity(phone, recent, withPhone)}, phone},
		"BSUID novo sem telefone":       {[]*ContactIdentity{identity(phone, old, withPhone), identity(userID, recent, nil)}, userID},
		"BSUID novo com outro telefone": {[]*ContactIdentity{identity(phone, old, withPhone), identity(userID, recent, map[string]string{"phone": "5511988880000"})}, userID},
		"só BSUID":                      {[]*ContactIdentity{identity(userID, old, nil)}, userID},
	} {
		contact := &Contact{Identities: tc.identities}
		assert.Equal(t, tc.want, contact.GetIdentityByChannel("whatsapp_official").Identifier, name)
	}
}
