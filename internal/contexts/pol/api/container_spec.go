package api

import "go.idp.xyz/idp-brant/internal/kernel"

// The container types a container_spec describes (apparel design 5.4). LCL is not one: a load that
// does not take a whole container has no capacity of its own to check.
const (
	Container20GP = "20GP"
	Container40GP = "40GP"
	Container40HQ = "40HQ"
)

var containerTypes = []string{Container20GP, Container40GP, Container40HQ}

// ContainerTypes returns the container types a container_spec may describe.
func ContainerTypes() []string { return append([]string(nil), containerTypes...) }

// ContainerSpec is the kind container_spec (apparel design 5.4, APP-D06): what the company plans a
// full container load with, as versioned configuration and never as a constant in code — the net
// volume a container of ContainerType takes (CBM) and the payload it carries (KG), each a
// kernel.QuantityFormat decimal string, positive. The numbers differ by carrier and customer, so a
// company may publish several configurations of one container type and the document that uses one
// names its revision (ConfigRef v1); the design's example is 40HQ at 68 CBM and 26,000 KG. Its
// validity is the revision's; life cycle, publication, ConfigRef v1 and ConfigGuard v1 are those of
// every kind. A configuration keeps its container type (IMMUTABLE_DEFINITION).
type ContainerSpec struct {
	Name          string
	ContainerType string `enum:"20GP,40GP,40HQ"`
	NetVolumeCbm  string // kernel.QuantityFormat, positive
	PayloadKg     string // kernel.QuantityFormat, positive
}

func (p *ContainerSpec) validate() error {
	known := false
	for _, t := range containerTypes {
		known = known || t == p.ContainerType
	}
	return first(field{"name", name(p.Name)}, field{"container_type", known},
		field{"net_volume_cbm", decimal(p.NetVolumeCbm, kernel.QuantityFormat)},
		field{"payload_kg", decimal(p.PayloadKg, kernel.QuantityFormat)})
}
