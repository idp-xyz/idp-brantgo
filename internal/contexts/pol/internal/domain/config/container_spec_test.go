package config

import (
	"testing"
	"time"
)

func containerSpec(kind, volume, payload string) Content {
	return Content{Kind: KindContainerSpec, ValidFrom: g4aFrom, ContainerSpec: &ContainerSpec{Name: kind + " planning", ContainerType: kind,
		NetVolumeCbm: volume, PayloadKg: payload}}
}

// A container specification states a positive net volume and a positive payload (apparel design 5.4,
// APP-D06: company configuration, never a constant in code); its stored form names all four members.
func TestContainerSpecContent(t *testing.T) {
	for _, c := range []struct {
		content Content
		want    string
	}{
		{containerSpec("40HQ", "68", "26000"), "OK"},
		{containerSpec("20GP", "28.5", "21700.5"), "OK"},
		{containerSpec("40HQ", "0", "26000"), "INVALID_KNOWN_VALUE /args/data/net_volume_cbm"},
		{containerSpec("40HQ", "0.000", "26000"), "INVALID_KNOWN_VALUE /args/data/net_volume_cbm"},
		{containerSpec("40HQ", "68", "0"), "INVALID_KNOWN_VALUE /args/data/payload_kg"},
	} {
		got := code(Validate("container.40hq", c.content))
		if got == "OK" {
			got = code(CheckReferences("container.40hq", c.content, Facts{}))
		}
		if got != c.want {
			t.Errorf("%+v: %s, want %s", *c.content.ContainerSpec, got, c.want)
		}
	}
	c := containerSpec("40HQ", "68", "26000")
	if refs := c.References(); len(refs) != 0 {
		t.Fatalf("a container specification names no other configuration: %+v", refs)
	}
	raw, err := c.DataJSON()
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"name":"40HQ planning","container_type":"40HQ","net_volume_cbm":"68","payload_kg":"26000"}`; string(raw) != want {
		t.Fatalf("stores %s", raw)
	}
	back := Content{Kind: KindContainerSpec, ValidFrom: g4aFrom}
	if err = back.DecodeData(raw); err != nil || *back.ContainerSpec != *c.ContainerSpec {
		t.Fatalf("%s reads back as %+v (%v)", raw, back.ContainerSpec, err)
	}
}

// A configuration stays the specification of one container type: the next revision changes the
// numbers and the validity, never the type.
func TestContainerSpecKeepsItsType(t *testing.T) {
	next := func(c Content) error {
		r := New(KindContainerSpec, "container.40hq")
		mustSave(t, r, containerSpec("40HQ", "68", "26000"), editor, 1, g4aFrom)
		if _, err := r.Publish(1, Facts{}, reviewer, 1, []string{"evidence"}, g4aFrom.Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
		mustSave(t, r, c, editor, 1, g4aFrom.Add(2*time.Hour))
		_, err := r.Publish(2, Facts{}, reviewer, 1, []string{"evidence"}, g4aFrom.Add(3*time.Hour))
		return err
	}
	if got := code(next(containerSpec("40HQ", "67.5", "26500"))); got != "OK" {
		t.Fatal(got)
	}
	if got := code(next(containerSpec("40GP", "58", "26000"))); got != "IMMUTABLE_DEFINITION /args/revision" {
		t.Fatal(got)
	}
}
