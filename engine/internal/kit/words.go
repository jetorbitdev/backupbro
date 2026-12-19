package kit

import (
	"crypto/rand"
	"math/big"
	"strings"
)

// words are short, unambiguous Indonesian nouns that are easy to read aloud
// and type on a phone.
var words = strings.Fields(`
abu air akar alas alun amplop anggur angin anting apel api arang arus asam atap
awan ayam bahu bakso balok bambu bantal batu bawang bayam bebek bekal belut benang
bensin beras besi bintang bola botol buah bubur bukit bulan bulu bumbu bunga buku
cabai cangkir capung cat cawan cemara cendol cerobong cincin cokelat cumi daun dahan
danau dapur dasi debu delima dermaga dinding domba duku durian ekor elang embun emas
gajah garam garpu gelas gema genteng gerbang gigi gitar gula gunung gurun hujan hutan
ikan ilalang intan jagung jahe jalan jambu jamur jangkar jari jaring jati jeruk jembatan
kabut kacang kadal kaki kaldu kapal kapas karang kasur katak kayu kecap kelapa kelinci
kemeja kentang kepiting kerang keris kertas kipas kopi kota kuda kunci kupu lada lampu
langit layang lebah lemari lilin limau lobak lumut madu mangga manggis markisa meja
melati menara merpati mutiara nanas nangka nasi obor ombak padi pagar pala panci pantai
papaya pasir payung pelangi pena pepaya perahu pinus piring pisang pohon pulau pupuk
rambutan rakit rantai rebana rotan rumput rusa sabun sagu salak sambal sapu sarung
sawah sayap selimut semangka sendok sepatu serai sereh siput sirsak sisir sungai susu
taman tali tangga tebing tebu tehel teko telur tembaga tempe tenda terang terompet
timun tiram topi tomat tongkat tulip ubi udang ular umbi untai wajan waru wortel
`)

const alnum = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"

func randInt(n int) int {
	v, err := rand.Int(rand.Reader, big.NewInt(int64(n)))
	if err != nil {
		panic(err)
	}
	return int(v.Int64())
}

// Password returns a readable repository password such as
// "tebing-mangga-7Q-sepatu-arus-41" (about 46 bits; restic stretches it with scrypt).
func Password() string {
	w := func() string { return words[randInt(len(words))] }
	code := string([]byte{alnum[randInt(8)+24], alnum[randInt(24)]})
	num := randInt(90) + 10
	return strings.Join([]string{w(), w(), code, w(), w(), itoa(num)}, "-")
}

func itoa(n int) string {
	return string([]byte{byte('0' + n/10), byte('0' + n%10)})
}
