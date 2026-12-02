package config

import (
	"regexp"
	"strconv"
	"strings"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// A document number is formed by the platform library's numbering (go.idp.xyz/idp-platform-go,
// owner decision 2026-12-02): the library parses the template, decides the period a counter
// belongs to and renders the number. This file is what POL still decides about a number_sequence,
// because the library does not: which of the library's tokens a document number may use, that a
// number is unique and reproducible from its counter value, and how many numbers a sequence holds.
// It names tokens and never renders one; POL's adapter (adapters/docnumber) asks the library for
// everything else when a draft is saved and when a number is issued.

// Resets of a number sequence: the period its counter belongs to. A template's reset is the one the
// library derives from its date tokens; the sequence states it so that the publisher reviews it.
const (
	ResetAnnual    = "annual"
	ResetQuarterly = "quarterly"
	ResetMonthly   = "monthly"
	ResetDaily     = "daily"
	ResetNever     = "never"
)

// Widths of a sequence token, the bounds a prefix-and-width sequence always had.
const (
	minSequenceWidth = 4
	maxSequenceWidth = 12
)

// numberToken matches the tokens of the library's template DSL a number_sequence may use:
//
//	{yyyy} {yy} {mm} {dd} {q}   the date in the sequence's time zone; the finest one is the reset
//	{seq:N} {seq36:N}           the counter value in N decimal or base-36 digits
//	{check}                     the check digit of check_algorithm over the digits before it
//
// The library knows more tokens, and POL refuses each for a reason: the context tokens ({type},
// {site}, {owner}, {region}, {le}) render a lower-case code or nothing; the time of day ({hh},
// {mi}, {ss}, {ms}) is not part of the period, so it would make two requests for one counter value
// differ without making a number unique; {rand} cannot be formed again from the issued record;
// {seqx} and {seqx36} need a secret Brant does not hold yet; {fy} and {fyyy} count a fiscal year
// under the key of the calendar year in the library version Brant pins, which repeats numbers
// (adapters/docnumber pins that behaviour in a test).
var numberToken = regexp.MustCompile(`\{(yyyy|yy|mm|dd|q|check|seq|seq36)(?::([0-9]{1,2}))?\}`)

// NumberFormat is what a number sequence asks of the library: the template in the library's DSL,
// the algorithm of its {check} token, and the largest counter value its sequence token holds.
type NumberFormat struct {
	Template       string
	CheckAlgorithm string
	Capacity       int64
}

// Format returns the format of n. A sequence of a prefix and a width is the template
// prefix{yyyy}-{seq:width}: the prefix, the year in the sequence's time zone, '-' and the yearly
// counter in width digits, which is what such a sequence always meant (Python QT-2026-00001). The
// library renders more digits when a counter outgrows its token; POL does not let it: a value
// above Capacity is SEQUENCE_EXHAUSTED (POL-INV-005). A width no token can have holds nothing.
func (n *NumberSequence) Format() NumberFormat {
	if n.Template == "" {
		return NumberFormat{Template: n.Prefix + "{yyyy}-{seq:" + strconv.Itoa(n.Width) + "}", Capacity: capacity(10, n.Width)}
	}
	f := NumberFormat{Template: n.Template, CheckAlgorithm: n.CheckAlgorithm}
	for _, m := range numberToken.FindAllStringSubmatch(n.Template, -1) {
		width, _ := strconv.Atoi(m[2])
		switch m[1] {
		case "seq":
			f.Capacity = capacity(10, width)
		case "seq36":
			f.Capacity = capacity(36, width)
		}
	}
	return f
}

// capacity returns radix^width - 1, the largest value of width digits, and 0 for a width outside
// 1 to 12 (36^12 is below 2^63).
func capacity(radix int64, width int) int64 {
	if width < 1 || width > maxSequenceWidth {
		return 0
	}
	limit := int64(1)
	for range width {
		limit *= radix
	}
	return limit - 1
}

// checkNumberTemplate judges the template of a sequence being saved (TEMPLATE_INVALID at the
// template): only the tokens above and literal upper-case letters, digits and hyphens, since a
// document number is ^[A-Z0-9][A-Z0-9-]{0,63}$; each token at most once; exactly one sequence
// token, 4 to 12 digits wide, so the sequence has a capacity; the whole period in the number ({dd}
// needs {mm}, {mm} and {q} need a year), or the first number of two periods would be the same; a
// check digit last, where the algorithms expect it, over a decimal counter, since the library's
// algorithms read digits only, with its algorithm stated, and no algorithm without the token.
func checkNumberTemplate(n *NumberSequence) error {
	t := n.Template
	if t == "" {
		if n.CheckAlgorithm != "" {
			return kernel.Reject(kernel.CodeInvalidKnownValue, "/args/data/check_algorithm", "A check algorithm belongs to a template with {check}")
		}
		return nil
	}
	bad := func(reason string) error {
		return kernel.RejectAs(CodeTemplateInvalid, Categories[CodeTemplateInvalid], "/args/data/template", reason)
	}
	if strings.Trim(numberToken.ReplaceAllString(t, ""), "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-") != "" || t[0] == '-' {
		return bad("A template holds upper-case letters, digits, hyphens after the first character, and the tokens {yyyy} {yy} {mm} {dd} {q} {seq:N} {seq36:N} {check}")
	}
	has := map[string]bool{}
	for _, m := range numberToken.FindAllStringSubmatch(t, -1) {
		name, width := m[1], m[2]
		if has[name] {
			return bad("A token appears once")
		}
		has[name] = true
		sequence := name == "seq" || name == "seq36"
		if w, _ := strconv.Atoi(width); sequence != (width != "") || sequence && (w < minSequenceWidth || w > maxSequenceWidth) {
			return bad("A sequence token states 4 to 12 digits; no other token takes a width")
		}
	}
	switch {
	case has["seq"] == has["seq36"]:
		return bad("A template has one sequence token, {seq:N} or {seq36:N}")
	case has["dd"] && !has["mm"], (has["mm"] || has["q"]) && !has["yyyy"] && !has["yy"]:
		return bad("A number states its whole period: {dd} with {mm}, {mm} and {q} with a year")
	case has["check"] && (has["seq36"] || !strings.HasSuffix(t, "{check}")):
		return bad("{check} is the last token and follows a decimal sequence")
	case has["check"] != (n.CheckAlgorithm != ""):
		return kernel.Reject(kernel.CodeInvalidKnownValue, "/args/data/check_algorithm", "A check algorithm is stated exactly when the template has {check}")
	}
	return nil
}
