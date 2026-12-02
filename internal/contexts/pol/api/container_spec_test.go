package api

import "testing"

// The kind container_spec (apparel design 5.4, APP-D06): the net volume and payload of a container
// type are versioned company configuration, never constants in code. The design's example is 40HQ
// at 68 CBM and 26,000 KG.
func TestContainerSpecContract(t *testing.T) {
	for _, c := range []struct {
		edit func(*ContainerSpec)
		want string
	}{
		{func(*ContainerSpec) {}, "OK"},
		{func(p *ContainerSpec) { p.ContainerType, p.NetVolumeCbm, p.PayloadKg = Container20GP, "28.5", "21700" }, "OK"},
		{func(p *ContainerSpec) { p.ContainerType = Container40GP }, "OK"},
		// Zero is refused by POL's rule (INVALID_KNOWN_VALUE); the contract checks the form.
		{func(p *ContainerSpec) { p.NetVolumeCbm = "0" }, "OK"},
		{func(p *ContainerSpec) { p.Name = "" }, "SCHEMA_INVALID /args/data/name"},
		{func(p *ContainerSpec) { p.ContainerType = "LCL" }, "SCHEMA_INVALID /args/data/container_type"},
		{func(p *ContainerSpec) { p.ContainerType = "40hq" }, "SCHEMA_INVALID /args/data/container_type"},
		{func(p *ContainerSpec) { p.ContainerType = "" }, "SCHEMA_INVALID /args/data/container_type"},
		{func(p *ContainerSpec) { p.NetVolumeCbm = "" }, "SCHEMA_INVALID /args/data/net_volume_cbm"},
		{func(p *ContainerSpec) { p.NetVolumeCbm = "68.0000001" }, "SCHEMA_INVALID /args/data/net_volume_cbm"},
		{func(p *ContainerSpec) { p.NetVolumeCbm = "6.8e1" }, "SCHEMA_INVALID /args/data/net_volume_cbm"},
		{func(p *ContainerSpec) { p.PayloadKg = "-1" }, "SCHEMA_INVALID /args/data/payload_kg"},
		{func(p *ContainerSpec) { p.PayloadKg = "26,000" }, "SCHEMA_INVALID /args/data/payload_kg"},
	} {
		d := valid()[KindContainerSpec]
		spec := *d.ContainerSpec
		c.edit(&spec)
		d.ContainerSpec = &spec
		if got := code(save(KindContainerSpec, d).Validate()); got != c.want {
			t.Errorf("%+v: %s, want %s", spec, got, c.want)
		}
	}
	if !KindKnown(KindContainerSpec) || !KindImplemented(KindContainerSpec) {
		t.Fatal("container_spec is a kind POL accepts")
	}
	// The role templates name no publisher of container specifications: the rule of the general kinds
	// applies (S5R-D30).
	if PublishCapability(KindContainerSpec) != PermissionAdministerConfigs {
		t.Fatal(PublishCapability(KindContainerSpec))
	}
	if err := (ConfigRef{Kind: KindContainerSpec, ConfigID: "container.40hq", Revision: 1}).Validate("/ref"); err != nil {
		t.Fatal(err)
	}
	if got := ContainerTypes(); len(got) != 3 || got[0] != Container20GP || got[1] != Container40GP || got[2] != Container40HQ {
		t.Fatal(got)
	}
}
