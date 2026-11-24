package service

import (
	"reflect"
	"strings"
	"testing"

	"sub2api-account-monitor/internal/repository"
	"sub2api-account-monitor/internal/statusimg"
)

// 卡片按窗口内请求数降序；请求数相同时沿用 sort_order。
func TestBuildStatusBoardOrdersByRequests(t *testing.T) {
	groups := []repository.PGGroup{group(1, "少"), group(2, "多"), group(3, "零A"), group(4, "中"), group(5, "零B")}
	now, window := boardNow(), boardWindow()
	points := []repository.GroupStatusTimelinePoint{
		{GroupID: 1, Bucket: bucketAt(now, window, 7), Ok: 5},
		{GroupID: 2, Bucket: bucketAt(now, window, 6), Ok: 400, Err: 10},
		{GroupID: 2, Bucket: bucketAt(now, window, 7), Ok: 100},
		{GroupID: 4, Bucket: bucketAt(now, window, 7), Ok: 50, Err: 50},
	}
	board := buildStatusBoard(groups, points, nil, now, window)
	var names []string
	for _, c := range board.Cards {
		names = append(names, c.Name)
	}
	want := []string{"多", "中", "少", "零A", "零B"}
	if !reflect.DeepEqual(names, want) {
		t.Fatalf("order = %v, want %v", names, want)
	}
}

// 老配置（只有排除集）按「全部公开减排除」换算；白名单生效后只认白名单。
func TestStatusPushIncludesLegacyAndWhitelist(t *testing.T) {
	groups := []repository.PGGroup{group(10, "A"), group(11, "B", exclusive()), group(13, "D"), group(14, "E")}

	legacy := StatusPushSettings{ExcludedGroupIDs: []int64{13}}
	if got := legacy.EffectiveIncludedIDs(groups); !reflect.DeepEqual(got, []int64{10, 14}) {
		t.Fatalf("老配置换算 = %v, want [10 14]", got)
	}

	white := StatusPushSettings{IncludedGroupIDs: []int64{13}, ExcludedGroupIDs: []int64{13}}
	white.normalize()
	if len(white.ExcludedGroupIDs) != 0 {
		t.Fatal("白名单生效后排除集应被清空")
	}
	if got := white.EffectiveIncludedIDs(groups); !reflect.DeepEqual(got, []int64{13}) {
		t.Fatalf("白名单 = %v, want [13]", got)
	}
	// 新增分组不会自动进入白名单（选择了才推）
	if white.includes()(99) {
		t.Fatal("未勾选的新分组不应被推送")
	}
	if !legacy.includes()(99) {
		t.Fatal("老配置下新分组沿用旧行为（未排除即推送）")
	}
}

func TestBoardHealthy(t *testing.T) {
	good := statusimg.Card{StatusLevel: "ok", Blocks: []statusimg.Block{{Score: 100, HasData: true}, {HasData: false}}}
	cases := []struct {
		name  string
		cards []statusimg.Card
		want  bool
	}{
		{"全部正常", []statusimg.Card{good, good}, true},
		{"无卡片", nil, true},
		{"无流量的灰块不算中断", []statusimg.Card{{StatusLevel: "none", Blocks: []statusimg.Block{{Score: 0, HasData: false}}}}, true},
		{"首字慢（60 分）不算中断", []statusimg.Card{{StatusLevel: "warn", Blocks: []statusimg.Block{{Score: 60, HasData: true}}}}, true},
		{"窗口内某块跌破 60", []statusimg.Card{good, {StatusLevel: "ok", Blocks: []statusimg.Block{{Score: 59, HasData: true}}}}, false},
		{"当前异常", []statusimg.Card{good, {StatusLevel: "bad"}}, false},
	}
	for _, c := range cases {
		if got := boardHealthy(c.cards); got != c.want {
			t.Errorf("%s: got %v want %v", c.name, got, c.want)
		}
	}
}

func TestStatusPushFooter(t *testing.T) {
	st := StatusPushSettings{FooterOK: "  ", FooterDegraded: strings.Repeat("长", statusPushMaxFooterRunes+10)}
	st.normalize()
	if st.footer(true) != DefaultStatusPushFooterOK {
		t.Errorf("空文案应回落默认，得到 %q", st.footer(true))
	}
	if n := len([]rune(st.footer(false))); n != statusPushMaxFooterRunes+1 { // +1 是省略号
		t.Errorf("超长文案应截断到 %d 字（含省略号），得到 %d", statusPushMaxFooterRunes+1, n)
	}
	if !strings.Contains(DefaultStatusPushFooterOK, "今日全程未中断") || strings.Contains(DefaultStatusPushFooterDegraded, "未中断") {
		t.Error("只有全部正常的文案才能承诺「未中断」")
	}
}

func TestImageFooterStripsEmoji(t *testing.T) {
	if got := imageFooter("🛡️ SupeAi 稳定 ✅"); got != "SupeAi 稳定" {
		t.Errorf("imageFooter = %q", got)
	}
	if got := imageFooter("安心接入，持续稳定。"); got != "安心接入，持续稳定。" {
		t.Errorf("中文与全角标点必须原样保留，得到 %q", got)
	}
}
