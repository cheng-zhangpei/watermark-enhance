package cryptocli

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
)

const TokenPrefix = "wm1."
const maxPayload = 4096

func Run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" {
		fmt.Fprintln(stdout, "Usage: wm-crypto keygen | encrypt [--context name] | decrypt [--context name]")
		if len(args) == 0 {
			return 2
		}
		return 0
	}
	if err := execute(args, stdin, stdout, stderr); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		fmt.Fprintln(stderr, "wm-crypto:", err)
		return 2
	}
	return 0
}

func execute(args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	action := args[0]
	if action == "keygen" && len(args) == 1 {
		var key [32]byte
		if _, err := rand.Read(key[:]); err != nil {
			return err
		}
		_, err := fmt.Fprintln(stdout, hex.EncodeToString(key[:]))
		return err
	}
	if action != "encrypt" && action != "decrypt" {
		return fmt.Errorf("expected keygen, encrypt, or decrypt")
	}
	flags := flag.NewFlagSet(action, flag.ContinueOnError)
	flags.SetOutput(stderr)
	scope := flags.String("context", "generic", "generic, image, file, or flow")
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("payload must be supplied on stdin")
	}
	switch *scope {
	case "generic", "image", "file", "flow":
	default:
		return fmt.Errorf("invalid context")
	}
	key, err := hex.DecodeString(os.Getenv("WATERMARK_CRYPTO_KEY"))
	if err != nil || len(key) != 32 {
		return fmt.Errorf("set WATERMARK_CRYPTO_KEY to a 32-byte hex key")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return err
	}
	aad := []byte("watermark-enhance/wm1/" + *scope)
	if action == "encrypt" {
		plain, err := io.ReadAll(io.LimitReader(stdin, maxPayload+1))
		if err != nil {
			return err
		}
		if len(plain) > maxPayload {
			return fmt.Errorf("payload must be at most %d bytes", maxPayload)
		}
		nonce := make([]byte, aead.NonceSize())
		if _, err := rand.Read(nonce); err != nil {
			return err
		}
		sealed := aead.Seal(nonce, nonce, plain, aad)
		_, err = fmt.Fprintln(stdout, TokenPrefix+base64.URLEncoding.EncodeToString(sealed))
		return err
	}
	return decrypt(stdin, stdout, aead, aad)
}

func decrypt(stdin io.Reader, stdout io.Writer, aead cipher.AEAD, aad []byte) error {
	overhead := aead.NonceSize() + aead.Overhead()
	maxToken := len(TokenPrefix) + base64.URLEncoding.EncodedLen(maxPayload+overhead)
	data, err := io.ReadAll(io.LimitReader(stdin, int64(maxToken+3)))
	if err != nil {
		return err
	}
	encoded, prefixed := strings.CutPrefix(strings.TrimSpace(string(data)), TokenPrefix)
	if !prefixed || len(data) > maxToken+2 {
		return fmt.Errorf("invalid watermark token")
	}
	sealed, err := base64.URLEncoding.Strict().DecodeString(encoded)
	if err != nil || len(sealed) < overhead || len(sealed) > maxPayload+overhead {
		return fmt.Errorf("invalid watermark token")
	}
	plain, err := aead.Open(nil, sealed[:aead.NonceSize()], sealed[aead.NonceSize():], aad)
	if err != nil {
		return fmt.Errorf("watermark token failed authentication")
	}
	_, err = stdout.Write(plain)
	return err
}
