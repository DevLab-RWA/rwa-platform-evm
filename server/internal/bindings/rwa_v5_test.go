package bindings

import (
	"fmt"
	"math/big"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"
)

func v5Config() ProjectConfig {
	cfg := v4Config()
	cfg.AuditorChangeDelay = big.NewInt(604800)
	return cfg
}

func TestUnpackDeployInputDecodesRwaV5(t *testing.T) {
	f := NewFactory()
	cfg := v5Config()
	data, err := f.PackDeploy(cfg)
	if err != nil {
		t.Fatal(err)
	}
	got, err := f.UnpackDeployInput(data)
	if err != nil {
		t.Fatal(err)
	}
	if got.Version != FactoryVersionV5 {
		t.Errorf("version = %q, want rwa-v5", got.Version)
	}
	if want, have := fmt.Sprintf("%+v", cfg), fmt.Sprintf("%+v", got.ProjectConfig); want != have {
		t.Errorf("v5 round trip:\n got %s\nwant %s", have, want)
	}
}

func TestUnpackDeployInputLeavesTheAuditorDelayNilBeforeV5(t *testing.T) {
	f := NewFactory()
	for version, pack := range map[string]func(ProjectConfig) ([]byte, error){
		FactoryVersionV2: f.PackDeployV2, FactoryVersionV3: f.PackDeployV3, FactoryVersionV4: f.PackDeployV4,
	} {
		data, err := pack(v5Config())
		if err != nil {
			t.Fatal(err)
		}
		got, err := f.UnpackDeployInput(data)
		if err != nil {
			t.Fatal(err)
		}
		if got.Version != version || got.AuditorChangeDelay != nil {
			t.Errorf("%s: decoded version %q, delay %v", version, got.Version, got.AuditorChangeDelay)
		}
	}
}

func TestRwaV5DeploySelectorIsPinned(t *testing.T) {
	f := NewFactory()
	v5 := f.ABI.Methods["deploy"].ID
	if got := fmt.Sprintf("%x", v5); got != "8230dab8" {
		t.Errorf("rwa-v5 deploy selector = %s, want 8230dab8", got)
	}
	if string(v5) == string(f.ABIV4.Methods["deploy"].ID) {
		t.Error("the rwa-v5 and rwa-v4 deploy selectors collide")
	}
}

func TestVersionPredicatesCoverV5(t *testing.T) {
	for version, want := range map[string][3]bool{
		"":               {false, false, false},
		"rwa-v6":         {false, false, false},
		FactoryVersionV2: {false, false, false},
		FactoryVersionV3: {true, false, false},
		FactoryVersionV4: {true, true, false},
		FactoryVersionV5: {true, true, true},
	} {
		if got := [3]bool{IsV3OrLater(version), IsV4OrLater(version), IsV5OrLater(version)}; got != want {
			t.Errorf("%q: v3/v4/v5 or later = %v, want %v", version, got, want)
		}
	}
	if ProjectDeployedLayout(FactoryVersionV5) != FactoryVersionV3 {
		t.Error("rwa-v5 must report the rwa-v3 event layout")
	}
}

func TestAuditorChangeCallsAndEvents(t *testing.T) {
	c := NewSupplyController()
	for name, sig := range map[string]string{
		"scheduleAuditorChange": "scheduleAuditorChange(address)",
		"acceptAuditorChange":   "acceptAuditorChange()",
		"cancelAuditorChange":   "cancelAuditorChange()",
		"auditorChangeDelay":    "auditorChangeDelay()",
	} {
		if string(c.ABI.Methods[name].ID) != string(selector(sig)) {
			t.Errorf("%s has the wrong selector", name)
		}
	}
	if c.EventID("AuditorChangeScheduled") != crypto.Keccak256Hash([]byte("AuditorChangeScheduled(address,address,uint48)")) {
		t.Error("AuditorChangeScheduled topic0 changed")
	}
	if _, err := c.UnpackAuditorChangeScheduled(common.BigToHash(big.NewInt(1)).Bytes(), []common.Hash{c.EventID("AuditorChangeScheduled")}); err == nil {
		t.Error("a log without its indexed addresses decoded without error")
	}
}
