package capability

import (
	cstapi "go.idp.xyz/idp-brant/internal/contexts/cst/api"
	evdapi "go.idp.xyz/idp-brant/internal/contexts/evd/api"
	inqapi "go.idp.xyz/idp-brant/internal/contexts/inq/api"
	trdapi "go.idp.xyz/idp-brant/internal/contexts/trd/api"
)

// sentences say what each capability does in one plain sentence, for the person who lets an agent use it
// (GET /ai/capabilities). Spec.Summary is not that text: it tells the model how to call the tool.
var sentences = map[string]string{
	evdapi.CommandRegisterSource:     "Registers the text of a file, a letter or a note as evidence that an inquiry can cite.",
	evdapi.CommandRegisterFile:       "Registers a business file (text, PDF or XLSX) as evidence.",
	inqapi.CommandSaveRfq:            "Saves a draft of a customer's inquiry; people check every line and confirm it.",
	cstapi.CommandSaveContext:        "Saves a draft of the terms an inquiry is costed under; a person verifies it.",
	cstapi.CommandSaveScenario:       "Saves a draft of a cost calculation: its inputs, prices and selections.",
	cstapi.CommandEvaluateScenario:   "Computes the result of a cost calculation and leaves its draft as it is.",
	trdapi.CommandSaveDraft:          "Saves a draft of a quote; people freeze, review and activate it.",
	trdapi.CommandRevise:             "Starts a new draft from a frozen revision of a quote.",
	trdapi.CommandUpdateMetadata:     "Changes the internal labels and the note of a quote, never what it offers.",
	trdapi.CommandRecordResponse:     "Records what a customer answered to a quote; a person verifies an acceptance.",
	trdapi.CommandPrepareOrder:       "Prepares a draft sales order from a verified acceptance, each time after a person approved the request.",
	trdapi.CommandRequestOrderReview: "Puts a draft sales order up for review, each time after a person approved the request.",
	ReadRfq:                          "Reads an inquiry and its lines.",
	ReadSnapshots:                    "Reads the frozen cost results of an inquiry and whether a quote can still use each.",
	ReadContext:                      "Reads the terms an inquiry is costed under.",
	ReadProposal:                     "Reads the unit price the company's rules give for each line of an inquiry.",
	ReadConfig:                       "Reads which configurations of one kind are in force, never what they contain.",
	ReadSku:                          "Reads a product's status, base unit and confirmed specifications.",
	ReadParty:                        "Reads a customer with its trading profile and its contacts.",
	ReadQuote:                        "Reads a quote with its revisions and lines.",
	ReadResponse:                     "Reads a customer's answer to a quote and the acceptance verified from it.",
	ReadOrder:                        "Reads a sales order and the quote it was made from.",
	ReadSource:                       "Reads the text of registered evidence.",
}

// Sentence says what the capability does in one plain sentence.
func (s Spec) Sentence() string { return sentences[s.Command] }
