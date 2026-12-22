//go:build integration

package xmpp

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/gif"
	"image/png"
	"testing"
)

// TestAvatarRemovalSeenByContact checks that after alice takes her avatar
// down, a contact's metadata fetch reports "no avatar" (ok false, no error)
// rather than an error - the daemon only drops its cached copy on the
// former.
func TestAvatarRemovalSeenByContact(t *testing.T) {
	aliceAcc := newAccount(t)
	bobAcc := newAccount(t)
	tlsConfig := devtestTLSConfig(t)
	ctx := context.Background()
	alice, err := Dial(ctx, aliceAcc.jid, aliceAcc.pw, tlsConfig)
	if err != nil {
		t.Fatalf("dial alice: %v", err)
	}
	defer alice.Close()
	bob, err := Dial(ctx, bobAcc.jid, bobAcc.pw, tlsConfig)
	if err != nil {
		t.Fatalf("dial bob: %v", err)
	}
	defer bob.Close()

	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	img.Set(1, 1, color.RGBA{R: 255, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	var anim bytes.Buffer
	pal := image.NewPaletted(image.Rect(0, 0, 4, 4), color.Palette{color.Black, color.White})
	if err := gif.EncodeAll(&anim, &gif.GIF{Image: []*image.Paletted{pal, pal}, Delay: []int{10, 10}}); err != nil {
		t.Fatal(err)
	}
	id, err := alice.PublishAvatar(ctx,
		AvatarImage{Data: buf.Bytes(), Type: "image/png", Width: 4, Height: 4},
		AvatarImage{Data: anim.Bytes(), Type: "image/gif", Width: 4, Height: 4})
	if err != nil {
		t.Fatalf("publish: %v", err)
	}
	infos, err := bob.FetchAvatarMetadata(ctx, aliceAcc.jid)
	if err != nil || len(infos) != 2 || infos[0].ID != id || infos[0].Type != "image/png" || infos[1].Type != "image/gif" {
		t.Fatalf("after publishing: infos=%+v err=%v, want PNG %s then GIF", infos, err, id)
	}
	for i, want := range [][]byte{buf.Bytes(), anim.Bytes()} {
		if data, err := bob.FetchAvatarData(ctx, aliceAcc.jid, infos[i].ID); err != nil || !bytes.Equal(data, want) {
			t.Fatalf("fetching %s: %d bytes, err %v", infos[i].Type, len(data), err)
		}
	}

	if err := alice.DeleteAvatar(ctx); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if infos, err = bob.FetchAvatarMetadata(ctx, aliceAcc.jid); err != nil || len(infos) != 0 {
		t.Fatalf("after deleting: infos=%+v err=%v, want no avatar and no error", infos, err)
	}
}
