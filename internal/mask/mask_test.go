package mask

import (
	"maps"
	"os"
	"strings"
	"testing"

	"golang.org/x/text/unicode/norm"
)

func checkText(t *testing.T, m *Masker, input, want string, counts map[string]int) {
	t.Helper()
	got, gotCounts := m.Text(input)
	// Never print the text or map on failure: either might contain a leaked value.
	if got != want {
		t.Errorf("redacted text mismatch (got %d bytes, want %d)", len(got), len(want))
	}
	if gotCounts == nil || !maps.Equal(gotCounts, counts) {
		t.Errorf("incorrect marker counts, want %v", counts)
	}
}

func TestText(t *testing.T) {
	const plain = "버전 v1.2.3, 부품 P-2026-01, 날짜 2026-12-29, 압력 5.0 bar"
	for _, tc := range []struct {
		name, input, want string
		counts            map[string]int
		extra             []string
	}{
		{"email", "담당자 user.one@example.com 확인", "담당자 [가림:email] 확인", map[string]int{"email": 1}, nil},
		{"phone", "연락처 010-1234-5678 / 02-555-0199", "연락처 [가림:phone] / [가림:phone]", map[string]int{"phone": 2}, nil},
		{"rrn", "식별 900101-1234567", "식별 [가림:rrn]", map[string]int{"rrn": 1}, nil},
		{"assignments", "token=ghp_" + "abc1234567890XYZ password=" + "mysecret", "[가림:secret] [가림:secret]", map[string]int{"secret": 2}, nil},
		{"custom", "작성 사번-123456", "작성 [가림:custom]", map[string]int{"custom": 1}, []string{`사번-[0-9]{6}`}},
		{"ordinary", plain, plain, map[string]int{}, nil},
		{"empty", "", "", map[string]int{}, nil},
		{"unicode", "앞🙂user+tag@example.org뒤☎01012345678끝", "앞🙂[가림:email]뒤☎[가림:phone]끝", map[string]int{"email": 1, "phone": 1}, nil},
		{"formats", "+82 10 1234 5678, 031.555.0199, 9001011234567", "[가림:phone], [가림:phone], [가림:rrn]", map[string]int{"phone": 2, "rrn": 1}, nil},
		{"keys", "sk-" + "proj-demo_123 ghp_" + "abcdef1234567890 AKIA" + "0123456789ABCDEF", "[가림:secret] [가림:secret] [가림:secret]", map[string]int{"secret": 3}, nil},
		{"bearer", "Authorization: bEaReR abc.def-123.ghi_+/==", "Authorization: [가림:secret]", map[string]int{"secret": 1}, nil},
		{"empty token segment", "Bearer abc..def.ghi", "[가림:secret]", map[string]int{"secret": 1}, nil},
		{"unclosed quote", "password=\"two words\n다음 줄", "[가림:secret]\n다음 줄", map[string]int{"secret": 1}, nil},
		{"quoted", `"API_KEY": "one \"two\", three", password='한 글; 값'`, "[가림:secret], [가림:secret]", map[string]int{"secret": 2}, nil},
		{"mixed", "api_key: aB+/cd==\naccess_token=Bearer abc.def\npassword=one@example.org", "[가림:secret]\n[가림:secret]\n[가림:secret]", map[string]int{"secret": 3}, nil},
		{"overlap", "부서-123456사번-123456", "[가림:custom][가림:custom]", map[string]int{"custom": 2}, []string{`부서-123`, `123456`, `사번-\d+`, `가림`, `^`}},
		{"duplicate", "token=ghp_" + "abc123", "[가림:secret]", map[string]int{"secret": 1}, []string{`token=\w+`, `ghp_`}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, err := New(tc.extra)
			if err != nil {
				t.Fatal(err)
			}
			checkText(t, m, tc.input, tc.want, tc.counts)
		})
	}
}

func TestInvalidPattern(t *testing.T) {
	m, err := New([]string{`사번-\d+`, `[sensitive`})
	if err == nil || m != nil || strings.Contains(err.Error(), "sensitive") {
		t.Fatal("invalid pattern must fail at construction without disclosing the pattern")
	}
}

func TestDocumentText(t *testing.T) {
	expected, err := os.ReadFile("../../samples/a/expected/read/docs/점검 안내서.md.json")
	if err != nil {
		t.Fatal(err)
	}
	broken, err := os.ReadFile("../../samples/a/docs/손상 문서.md")
	if err != nil {
		t.Fatal(err)
	}
	var m Masker
	checkText(t, &m, string(expected), string(expected), map[string]int{})
	prefix := string(broken) + "\xff\n" + `C:\점검 자료\점검 안내서.md` + "\n"
	large := strings.Repeat("압력 10 bar\n", 20000)
	checkText(t, &m, prefix+"password=demo\n"+large+"end@example.org",
		prefix+"[가림:secret]\n"+large+"[가림:email]", map[string]int{"secret": 1, "email": 1})
}

func TestCredentialFormats(t *testing.T) {
	var m Masker
	for _, key := range []string{"AWS_SECRET_ACCESS_KEY", "SECRET_KEY_BASE", "private_key", "비밀번호", "암호", "DbPaSsWoRd2", "관리자암호값", "TmpToKenV2", "backup_PRIVATE_KEY_file"} {
		for _, sep := range []string{"=", " : "} {
			checkText(t, &m, key+sep+"fake"+"Value!", "[가림:secret]", map[string]int{"secret": 1})
		}
	}
	for _, value := range []string{
		"-----BEGIN " + "PRIVATE KEY-----\nsynthetic\n-----END " + "PRIVATE KEY-----",
		"-----BEGIN " + "RSA PRIVATE KEY-----\r\nsynthetic\r\n-----END " + "RSA PRIVATE KEY-----",
		"xoxb-" + "123456789012-abcdefghijklmnop", "xoxp-" + "123-456-test",
		"AIza" + "SyA1234567890abcdefghijklmnopqrstuv",
		"eyJ" + "hbGciOiJIUzI1NiJ9." + "eyJ" + "zdWIiOiIxIn0." + "c2lnbmF0dXJl",
	} {
		checkText(t, &m, "앞 "+value+" 뒤", "앞 [가림:secret] 뒤", map[string]int{"secret": 1})
	}
	checkText(t, &m, "postgres://"+"u:pw"+"@host", "[가림:secret]host", map[string]int{"secret": 1})
}

func TestSecretLabel(t *testing.T) {
	for _, s := range []string{
		"**비밀번호**: ", "`password`: ", "**Password:** ", "비밀번호\u00a0: ", "비밀번호\u3000: ",
		"password := \"", "'password' => '", "password == \"", "password=abc,", "비밀번호: abc;",
		"prefixＰＡＳＳＷＤsuffix", "[Ｓｅ]ＣＲＥＴ", "[pri_vate]\u2002\u00a0 \t\u3000KEY",
		"private_key", "private-key", "t\u200bo\u200ck\u200de\ufeffn", "비\\밀~번~호", "암‘호’", "API_KEY", "p**w**d",
	} {
		if !SecretLabel(s + "가상" + "값") {
			t.Errorf("missed label %q", s)
		}
	}
	for _, s := range []string{"", "공개 문단", "점검 항목", "private2key", "api<bravo>key", "사번-123456", "계정", "가동 압력"} {
		if SecretLabel(s) {
			t.Errorf("unexpected label in %q", s)
		}
	}
}

func TestNormalizedAssignments(t *testing.T) {
	var m Masker
	for _, name := range []string{
		"private\nkey", "API\r\nKey", "API<br>Key", "API<br/>Key", "api<BR />key",
		"API<Br class=\"wrap\">Key", norm.NFD.String("비밀번호"), "비밀 번호",
		"pass\u00adword", "pass\u2060word", "ＰＡＳＳ\tＷＯＲＤ", "ｐｗｄ", "암  호",
		"s~e'c_r.e!t", "p\u200ba\u200cs\u200ds\ufeffwd", "t\no k-e_n",
	} {
		if !SecretLabel("prefix" + name + "suffix") {
			t.Errorf("missed name %q", name)
		}
		checkText(t, &m, name+" = "+"가상"+"대입값", "[가림:secret]", map[string]int{"secret": 1})
	}
}
