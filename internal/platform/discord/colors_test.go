package discord

import (
	"math"
	"testing"
	"time"

	"github.com/disgoorg/disgo/discord"

	"github.com/nithron/niro/internal/modules/guardian"
)

func luminance(rgb int) float64 {
	ch := func(v int) float64 {
		c := float64(v) / 255
		if c <= 0.04045 {
			return c / 12.92
		}
		return math.Pow((c+0.055)/1.055, 2.4)
	}
	return 0.2126*ch(rgb>>16&0xFF) + 0.7152*ch(rgb>>8&0xFF) + 0.0722*ch(rgb&0xFF)
}

func contrast(a, b int) float64 {
	x, y := luminance(a), luminance(b)
	if x < y {
		x, y = y, x
	}
	return (x + 0.05) / (y + 0.05)
}

// Every bar holds 3:1 (a line, WCAG 1.4.11) on Discord's dark and light
// grounds: the chat and the container inside it.
func TestBarsReadOnBothDiscordThemes(t *testing.T) {
	grounds := map[string]int{"dark chat": 0x313338, "dark container": 0x2B2D31, "light chat": 0xFFFFFF, "light container": 0xF2F3F5}
	bars := map[string]int{"pass": barPass, "earlier": barEarlier, "failed": barFailed}
	for name, bar := range bars {
		for g, ground := range grounds {
			if r := contrast(bar, ground); r < 3 {
				t.Errorf("%s bar #%06X on %s #%06X: %.2f:1, want 3:1", name, bar, g, ground, r)
			}
		}
	}
}

func TestUnlockKeepsOtherChanges(t *testing.T) {
	// Before the lock: @everyone could attach files, nothing else set.
	st := guardian.LockState{HadOverwrite: true, Allow: int64(discord.PermissionAttachFiles)}
	// During the lock an admin also denied Embed Links.
	now := &discord.RolePermissionOverwrite{Allow: discord.PermissionAttachFiles, Deny: lockBits | discord.PermissionEmbedLinks}
	allow, deny := unlockedOverwrite(st, now)
	if allow != discord.PermissionAttachFiles || deny != discord.PermissionEmbedLinks {
		t.Errorf("allow %d deny %d: want the lock undone and Embed Links still denied", allow, deny)
	}
	// Cache miss: the saved overwrite as it was.
	if a, d := unlockedOverwrite(st, nil); a != discord.PermissionAttachFiles || d != 0 {
		t.Errorf("cache miss: allow %d deny %d", a, d)
	}
}

func TestPendingBanTokens(t *testing.T) {
	var p pendingBans
	pb := pendingBan{expires: time.Now().Add(time.Minute)}
	a, b := p.put(pb), p.put(pb)
	if len(a) != 32 || a == b {
		t.Fatalf("tokens %q %q: want two distinct 128-bit hex tokens", a, b)
	}
	got, ok := p.take(a)
	if !ok {
		t.Fatal("take failed")
	}
	p.restore(a, got) // pressed by someone else: the same buttons keep working
	if _, ok := p.take(a); !ok {
		t.Fatal("restored token not found")
	}
	if _, ok := p.take(a); ok {
		t.Fatal("token is single-use")
	}
}

func TestGuardianBars(t *testing.T) {
	cases := []struct {
		ev   guardian.Event
		want int
	}{
		{guardian.Event{Status: guardian.StatusOpen}, barEarlier},
		{guardian.Event{Status: guardian.StatusActive}, barEarlier},
		{guardian.Event{Status: guardian.StatusRestored}, barPass},
		{guardian.Event{Status: guardian.StatusEnded}, barPass},
		{guardian.Event{Status: guardian.StatusBanned}, barNone},
		{guardian.Event{Status: guardian.StatusKept}, barNone},
		{guardian.Event{Response: guardian.ResponseKick}, barNone},
		{guardian.Event{Response: guardian.ResponseDelete}, barNone},
		{guardian.Event{}, barEarlier},
	}
	for _, c := range cases {
		if got := guardianColor(c.ev); got != c.want {
			t.Errorf("status %q response %q: bar #%06X, want #%06X", c.ev.Status, c.ev.Response, got, c.want)
		}
	}
}
