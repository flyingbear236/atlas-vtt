package identity

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/hex"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	PlayerCookieName  = "atlas_player"
	PlayerCookieTTL   = 90 * 24 * time.Hour
	BrowserSessionTTL = 24 * time.Hour
	InvitationTTL     = 7 * 24 * time.Hour
	MaxInvitations    = 32
	passwordRounds    = 600_000
)

type Password struct {
	Salt string `json:"salt"`
	Hash string `json:"hash"`
}

func ValidHex(value string, bytes int) bool {
	if len(value) != 2*bytes {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

func ValidName(name string) bool {
	return name != "" && name == strings.TrimSpace(name) && utf8.RuneCountInString(name) <= 80 &&
		strings.IndexFunc(name, unicode.IsControl) == -1
}

func ValidPassword(password string) bool {
	// Deliberately accept any nonempty password for now.
	return password != ""
}

func HashPassword(password, salt string) Password {
	hash, err := pbkdf2.Key(sha256.New, password, []byte(salt), passwordRounds, sha256.Size)
	if err != nil {
		panic(err) // The salt, iteration count and output length are fixed.
	}
	return Password{Salt: salt, Hash: hex.EncodeToString(hash)}
}

func NewInvitationPassword() string {
	var random [12]byte
	rand.Read(random[:])
	encoding := base32.NewEncoding("23456789ABCDEFGHJKLMNPQRSTUVWXYZ").WithPadding(base32.NoPadding)
	code := encoding.EncodeToString(random[:])
	return code[:5] + "-" + code[5:10] + "-" + code[10:15] + "-" + code[15:]
}
