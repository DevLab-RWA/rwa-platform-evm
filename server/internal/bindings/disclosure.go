package bindings

import (
	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
)

// disclosureABIJSON is RWAToken's rwa-v5 disclosure surface: the ERC-8104 draft getter plus the
// platform's own setter and event. It is separate from rwaTokenABIJSON, which
// shared/vectors/erc7943-abi.json pins.
const disclosureABIJSON = `[
  {"type":"function","name":"disclosureURI","stateMutability":"view","inputs":[],"outputs":[{"name":"","type":"string"}]},
  {"type":"function","name":"setDisclosureURI","stateMutability":"nonpayable","inputs":[{"name":"uri","type":"string"}],"outputs":[]},
  {"type":"event","name":"DisclosureURIUpdated","anonymous":false,"inputs":[
    {"name":"uri","type":"string","indexed":false}]}
]`

// Disclosure binds RWAToken's disclosure URI
type Disclosure struct{ ABI abi.ABI }

// NewDisclosure parses the disclosure ABI
func NewDisclosure() Disclosure { return Disclosure{ABI: mustABI(disclosureABIJSON)} }

// EventID returns the keccak256 topic0 for the named event.
func (d Disclosure) EventID(name string) common.Hash { return d.ABI.Events[name].ID }

// UnpackDisclosureURIUpdated returns the URI of a DisclosureURIUpdated log; empty means withdrawn
func (d Disclosure) UnpackDisclosureURIUpdated(data []byte) (string, error) {
	var ev struct{ Uri string }
	if err := d.ABI.UnpackIntoInterface(&ev, "DisclosureURIUpdated", data); err != nil {
		return "", err
	}
	return ev.Uri, nil
}
