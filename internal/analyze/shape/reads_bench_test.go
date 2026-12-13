package shape

import "testing"

func BenchmarkReads(b *testing.B) {
	text := "const res = await fetch('/api/users')\n" +
		"const data = await res.json()\n" +
		"console.log(data.name, data.email, data['id'])\n" +
		"return data.items\n"
	b.ReportAllocs()
	for b.Loop() {
		Reads(text, 1)
	}
}
