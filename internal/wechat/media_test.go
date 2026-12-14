package wechat

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/soundadam/chatvault/internal/vault"
)

func pbBytes(num int, data []byte) []byte {
	tag := uint64((num << 3) | 2)
	var out []byte
	out = appendVarint(out, tag)
	out = appendVarint(out, uint64(len(data)))
	return append(out, data...)
}

func pbVarint(num int, v uint64) []byte {
	var out []byte
	out = appendVarint(out, uint64(num<<3))
	return appendVarint(out, v)
}

func appendVarint(b []byte, v uint64) []byte {
	for v >= 0x80 {
		b = append(b, byte(v)|0x80)
		v >>= 7
	}
	return append(b, byte(v))
}

func TestPackedInfoParsers(t *testing.T) {
	filePB := pbBytes(7, pbBytes(1, pbBytes(2, []byte("contract_2025.pdf"))))
	if got := PackedFileName(filePB); got != "contract_2025.pdf" {
		t.Fatalf("PackedFileName = %q, want contract_2025.pdf", got)
	}

	stem := "0123456789abcdef0123456789abcdef"
	vidNested := pbBytes(4, pbBytes(1, []byte(stem)))
	if got := PackedVideoStem(vidNested); got != stem {
		t.Fatalf("PackedVideoStem(nested) = %q, want %q", got, stem)
	}
	vidDirect := pbBytes(4, []byte(stem))
	if got := PackedVideoStem(vidDirect); got != stem {
		t.Fatalf("PackedVideoStem(direct) = %q, want %q", got, stem)
	}

	imgNested := pbBytes(3, append(append(pbVarint(1, 0), pbVarint(2, 0)...), pbBytes(3, []byte(stem))...))
	if got := PackedImageStem(imgNested); got != stem {
		t.Fatalf("PackedImageStem = %q, want %q", got, stem)
	}
}

type stubDecoder struct {
	fn      func(srcPath string) ([]byte, string, error)
	payload []byte
	ext     string
}

func (s stubDecoder) DecodeImage(_ context.Context, srcPath string) ([]byte, string, error) {
	if s.fn != nil {
		return s.fn(srcPath)
	}
	return s.payload, s.ext, nil
}

func TestMediaIndexResolve(t *testing.T) {
	ctx := context.Background()
	v, err := vault.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()

	acctDir := filepath.Join(t.TempDir(), "wxid_me_1234")
	plainDir := filepath.Join(t.TempDir(), "plain")
	acct := Account{Dir: acctDir}

	ts := time.Date(2025, 11, 15, 14, 0, 0, 0, time.Local).Unix()
	mo := "2025-11"
	chat := "wxid_bob"

	// Create on-disk files.
	mustWrite := func(rel string, data []byte) {
		t.Helper()
		p := filepath.Join(acctDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	mustWrite("msg/file/"+mo+"/spec_final.pdf", []byte("pdf-bytes-1"))
	mustWrite("msg/file/2025-09/via_hardlink.docx", []byte("docx-bytes-2"))
	vStem := "aaaa1111bbbb2222cccc3333dddd4444"
	mustWrite("msg/video/"+mo+"/"+vStem+".mp4", []byte("mp4-bytes"))
	mustWrite("msg/video/"+mo+"/"+vStem+"_thumb.jpg", []byte("jpg-thumb"))
	iStem := "1111aaaa2222bbbb3333cccc4444dddd"
	mustWrite("msg/attach/"+md5Hex(chat)+"/"+mo+"/Img/"+iStem+".dat", []byte("std-img"))
	mustWrite("msg/attach/"+md5Hex(chat)+"/"+mo+"/Img/"+iStem+"_h.dat", []byte("hd-img"))
	mustWrite("msg/attach/"+md5Hex(chat)+"/"+mo+"/Img/"+iStem+"_t.dat", []byte("thumb-img"))

	// Create hardlink.db.
	hlPath := filepath.Join(plainDir, "hardlink", "hardlink.db")
	if err := os.MkdirAll(filepath.Dir(hlPath), 0o755); err != nil {
		t.Fatal(err)
	}
	hdb, err := sql.Open("sqlite", hlPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := hdb.Exec(`
		CREATE TABLE dir2id(username TEXT PRIMARY KEY);
		CREATE TABLE file_hardlink_info_v4(md5 TEXT, file_name TEXT, dir1 INTEGER, dir2 INTEGER, type INTEGER);
		CREATE TABLE video_hardlink_info_v4(md5 TEXT, file_name TEXT, dir1 INTEGER, dir2 INTEGER, type INTEGER);
		CREATE TABLE image_hardlink_info_v4(md5 TEXT, file_name TEXT, dir1 INTEGER, dir2 INTEGER, type INTEGER);
		INSERT INTO dir2id(rowid, username) VALUES (1, '2025-09');
		INSERT INTO file_hardlink_info_v4(md5, file_name, dir1, dir2, type) VALUES ('deadbeef', 'via_hardlink.docx', 1, 0, 1);
	`); err != nil {
		t.Fatal(err)
	}
	hdb.Close()

	// Create media_0.db with valid SILK voice and an all-zero placeholder.
	mdbPath := filepath.Join(plainDir, "message", "media_0.db")
	if err := os.MkdirAll(filepath.Dir(mdbPath), 0o755); err != nil {
		t.Fatal(err)
	}
	mdb, err := sql.Open("sqlite", mdbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mdb.Exec(`
		CREATE TABLE Name2Id(user_name TEXT PRIMARY KEY);
		CREATE TABLE VoiceInfo(chat_name_id INTEGER, create_time INTEGER, local_id INTEGER, svr_id INTEGER, voice_data BLOB, data_index TEXT);
		INSERT INTO Name2Id(rowid, user_name) VALUES (1, 'wxid_bob');
	`); err != nil {
		t.Fatal(err)
	}
	if _, err := mdb.Exec(`INSERT INTO VoiceInfo VALUES (1, ?, 10, 9001, ?, '0')`, ts, append([]byte("\x02#!SILK_V3"), 1, 2, 3)); err != nil {
		t.Fatal(err)
	}
	if _, err := mdb.Exec(`INSERT INTO VoiceInfo VALUES (1, ?, 11, 9002, ?, '0')`, ts+1, make([]byte, 32)); err != nil {
		t.Fatal(err)
	}
	mdb.Close()

	// Seed vault messages.
	src, err := v.EnsureSource(ctx, "wechat", acct.ID(), acct.Username())
	if err != nil {
		t.Fatal(err)
	}
	run, err := v.BeginRun(ctx, src, "test")
	if err != nil {
		t.Fatal(err)
	}
	if err := run.Messages(ctx, chat, []vault.Message{
		{
			ServerID: 1, LocalID: 1, SortSeq: 1, LocalType: 49 | (6 << 32), Time: ts,
			Content:    []byte(`<msg><appmsg><title>spec.pdf</title><type>6</type><appattach><fileext>pdf</fileext></appattach></appmsg></msg>`),
			PackedInfo: pbBytes(7, pbBytes(1, pbBytes(2, []byte("spec_final.pdf")))),
		},
		{
			ServerID: 2, LocalID: 2, SortSeq: 2, LocalType: 49 | (6 << 32), Time: ts + 1,
			Content: []byte(`<msg><appmsg><title>doc.docx</title><md5>DEADBEEF</md5><type>6</type><appattach><fileext>docx</fileext></appattach></appmsg></msg>`),
		},
		{
			ServerID: 3, LocalID: 3, SortSeq: 3, LocalType: 43, Time: ts + 2,
			Content:    []byte(`<msg><videomsg length="9" playlength="2"/></msg>`),
			PackedInfo: pbBytes(4, pbBytes(1, []byte(vStem))),
		},
		{
			ServerID: 9001, LocalID: 10, SortSeq: 4, LocalType: 34, Time: ts + 3,
			Content: []byte(`<msg><voicemsg voicelength="2100"/></msg>`),
		},
		{
			ServerID: 9002, LocalID: 11, SortSeq: 5, LocalType: 34, Time: ts + 4,
			Content: []byte(`<msg><voicemsg voicelength="1500"/></msg>`),
		},
		{
			ServerID: 6, LocalID: 6, SortSeq: 6, LocalType: 3, Time: ts + 5,
			Content:    []byte(`<msg><img md5="123" length="50"/></msg>`),
			PackedInfo: pbBytes(3, pbBytes(1, []byte(iStem))),
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := run.Finish(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := v.Reparse(ctx, nil); err != nil {
		t.Fatal(err)
	}

	idx, err := OpenMediaIndex(ctx, acct, plainDir)
	if err != nil {
		t.Fatal(err)
	}
	defer idx.Close()

	cands, err := v.PendingMedia(ctx, src.ID, false, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(cands) != 6 {
		t.Fatalf("PendingMedia = %d, want 6", len(cands))
	}

	var atts []vault.Attachment
	for _, c := range cands {
		got, err := idx.Resolve(ctx, v, c, nil)
		if err != nil {
			t.Fatalf("Resolve(%s): %v", c.Kind, err)
		}
		atts = append(atts, got...)
	}
	if _, err := v.UpsertAttachments(ctx, atts); err != nil {
		t.Fatal(err)
	}

	// Verify expectations:
	// 2 stored files, 1 stored video + 1 stored thumb, 1 stored silk voice + 1 missing zero voice, 1 pending hd image.
	byRoleStatus := map[string]int{}
	for _, a := range atts {
		byRoleStatus[a.Role+":"+a.Status]++
		if a.Role == "image" && a.Variant != "hd" {
			t.Fatalf("image variant = %q, want hd (_h.dat priority)", a.Variant)
		}
		if a.Role == "voice" && a.Status == vault.MediaStored && a.Ext != "silk" {
			t.Fatalf("voice ext = %q, want silk", a.Ext)
		}
	}
	for k, want := range map[string]int{
		"file:stored":   2,
		"video:stored":  1,
		"thumb:stored":  1,
		"voice:stored":  1,
		"voice:missing": 1,
		"image:pending": 1,
	} {
		if byRoleStatus[k] != want {
			t.Fatalf("count[%s] = %d, want %d (all=%v)", k, byRoleStatus[k], want, byRoleStatus)
		}
	}

	// Now resolve pending image with a stub AssetDecoder.
	cands2, err := v.PendingMedia(ctx, src.ID, false, true)
	if err != nil {
		t.Fatal(err)
	}
	var imgAtt vault.Attachment
	for _, c := range cands2 {
		if c.Kind != "image" {
			continue
		}
		got, err := idx.Resolve(ctx, v, c, stubDecoder{payload: []byte("fake-jpg"), ext: "jpg"})
		if err != nil {
			t.Fatal(err)
		}
		imgAtt = got[0]
	}
	if imgAtt.Status != vault.MediaStored || imgAtt.Ext != "jpg" || imgAtt.Variant != "hd" {
		t.Fatalf("decoded image attachment = %+v", imgAtt)
	}

	// Verify empty HD placeholder falls back to std, and empty HD+std falls back to thumb.
	for _, c := range cands2 {
		if c.Kind != "image" {
			continue
		}
		gotStd, err := idx.Resolve(ctx, v, c, stubDecoder{
			fn: func(srcPath string) ([]byte, string, error) {
				if filepath.Base(srcPath) == iStem+"_h.dat" {
					return nil, "", ErrAssetEmpty
				}
				return []byte("std-jpg"), "jpg", nil
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		if gotStd[0].Status != vault.MediaStored || gotStd[0].Variant != "std" {
			t.Fatalf("fallback attachment = %+v, want stored std", gotStd[0])
		}

		gotThumb, err := idx.Resolve(ctx, v, c, stubDecoder{
			fn: func(srcPath string) ([]byte, string, error) {
				if filepath.Base(srcPath) != iStem+"_t.dat" {
					return nil, "", ErrAssetEmpty
				}
				return []byte("thumb-jpg"), "jpg", nil
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		if gotThumb[0].Status != vault.MediaStored || gotThumb[0].Variant != "thumb" {
			t.Fatalf("fallback attachment = %+v, want stored thumb", gotThumb[0])
		}

		gotMiss, err := idx.Resolve(ctx, v, c, stubDecoder{
			fn: func(string) ([]byte, string, error) {
				return nil, "", ErrAssetEmpty
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		if gotMiss[0].Status != vault.MediaMissing {
			t.Fatalf("all-empty attachment = %+v, want missing", gotMiss[0])
		}
	}
	// Upgrading a stored image decodes only strictly better variants, and
	// finding none returns nothing, so the stored row stays.
	for _, c := range cands2 {
		if c.Kind != "image" {
			continue
		}
		var decoded []string
		dec := stubDecoder{fn: func(srcPath string) ([]byte, string, error) {
			decoded = append(decoded, filepath.Base(srcPath))
			if filepath.Base(srcPath) == iStem+"_h.dat" {
				return nil, "", ErrAssetEmpty
			}
			return []byte("better-" + filepath.Base(srcPath)), "jpg", nil
		}}
		c.StoredVariant = "std"
		got, err := idx.Resolve(ctx, v, c, dec)
		if err != nil || len(got) != 0 {
			t.Fatalf("std upgrade with an empty HD = %+v, %v; want nothing", got, err)
		}
		if len(decoded) != 1 || decoded[0] != iStem+"_h.dat" {
			t.Fatalf("std upgrade decoded %v, want only the HD file", decoded)
		}
		decoded = nil
		c.StoredVariant = "thumb"
		got, err = idx.Resolve(ctx, v, c, dec)
		if err != nil || len(got) != 1 || got[0].Variant != "std" || got[0].Status != vault.MediaStored {
			t.Fatalf("thumb upgrade = %+v, %v; want stored std", got, err)
		}
		c.StoredVariant = "hd"
		decoded = nil
		if got, err := idx.Resolve(ctx, v, c, dec); err != nil || len(got) != 0 || len(decoded) != 0 {
			t.Fatalf("hd upgrade = %+v, %v, decoded %v; want nothing", got, err, decoded)
		}
		c.StoredVariant = "thumb"
		if got, err := idx.Resolve(ctx, v, c, nil); err != nil || len(got) != 0 {
			t.Fatalf("thumb upgrade without a decoder = %+v, %v; want nothing", got, err)
		}
	}
}
