package api

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"go.idp.xyz/idp-brant/internal/kernel"
)

var currencyCode = regexp.MustCompile(`^[A-Z]{3}$`)

func schema(path string) error { return kernel.Reject(kernel.CodeSchemaInvalid, path, "") }

func invalid(path, reason string) error {
	return kernel.Reject(kernel.CodeInvalidKnownValue, path, reason)
}

// text reports whether s is 1 to max characters of valid UTF-8, not only white space, without control characters.
func text(s string, max int) bool {
	n := utf8.RuneCountInString(s)
	return n >= 1 && n <= max && utf8.ValidString(s) && strings.TrimSpace(s) != "" && strings.IndexFunc(s, unicode.IsControl) < 0
}

func positive(s string, f kernel.DecimalFormat) bool {
	d, err := kernel.ParseDecimal(s, f)
	return err == nil && d.Sign() > 0
}

// minorAmount reports whether s is an amount in minor units, which may be negative.
func minorAmount(s string) bool {
	body := strings.TrimPrefix(s, "-")
	return body != "" && len(body) <= kernel.MaxMinorDigits && strings.Trim(body, "0123456789") == "" && (body[0] != '0' || s == "0")
}

// ids refuses a list that is longer than max, shorter than min, or names an identifier twice.
func ids(list []string, min, max int, path string) error {
	if len(list) < min || len(list) > max {
		return schema(path)
	}
	for i, id := range list {
		if !kernel.ValidIdentifier(id) || slices.Contains(list[:i], id) {
			return schema(path + "/" + strconv.Itoa(i))
		}
	}
	return nil
}

// member is a member of a command that is not what its contract says when ok is false.
type member struct {
	path string
	ok   bool
}

// check refuses the first member that is not ok. The idempotency key, the object's ID at idPath and its expected
// version, at least min, come first.
func check(key, idPath, id string, version, min int64, members ...member) error {
	head := []member{{"/idempotency_key", kernel.ValidIdentifier(key)}, {"/args/" + idPath, kernel.ValidIdentifier(id)},
		{"/args/expected_version", version >= min && version <= maxVersion}}
	for _, m := range append(head, members...) {
		if !m.ok {
			return schema(m.path)
		}
	}
	return nil
}

func numbered(v int64) member { return member{"/args/version", v >= 1 && v <= maxVersion} }

func reason(s string) member { return member{"/args/reason", text(s, MaxReason)} }

// Validate checks the closed contract.
func (c RegisterCounterpart) Validate() error {
	if err := check(c.IdempotencyKey, "counterpart_company_id", c.CounterpartCompanyID, c.ExpectedVersion, 0,
		member{"/args/party_id", kernel.ValidIdentifier(c.PartyID)}, member{"/args/side", slices.Contains(Sides, c.Side)}); err != nil {
		return err
	}
	return ids(c.EvidenceIDs, 1, MaxEvidence, "/args/evidence_ids")
}

// Validate checks the closed contract.
func (c CloseCounterpart) Validate() error {
	return check(c.IdempotencyKey, "counterpart_company_id", c.CounterpartCompanyID, c.ExpectedVersion, 1, reason(c.Reason))
}

// Validate checks the closed contract.
func (c ProposeAgreement) Validate() error {
	id := c.AgreementID
	if id == "" && c.ExpectedVersion == 0 {
		id = "new" // the server names it
	}
	from, fromOK := timestamp(c.ValidFrom)
	until, untilOK := timestamp(c.ValidUntil)
	if err := check(c.IdempotencyKey, "agreement_id", id, c.ExpectedVersion, 0,
		member{"/args/expected_version", c.AgreementID == "" || c.ExpectedVersion > 0},
		member{"/args/counterpart_company_id", kernel.ValidIdentifier(c.CounterpartCompanyID)},
		member{"/args/side", c.Side == SideSells || c.Side == SideBuys}, member{"/args/number", text(c.Number, MaxNumber)},
		member{"/args/currency", currencyCode.MatchString(c.Currency)}, member{"/args/group_currency", currencyCode.MatchString(c.GroupCurrency)},
		member{"/args/trade_terms", text(c.TradeTerms, MaxTradeTerms)}, member{"/args/payment_days", c.PaymentDays >= 0 && c.PaymentDays <= MaxDays},
		member{"/args/notice_days", c.NoticeDays >= 0 && c.NoticeDays <= MaxDays}, member{"/args/valid_from", fromOK},
		member{"/args/valid_until", untilOK && from.Before(until)}); err != nil {
		return err
	}
	if err := ids(c.SkuIDs, 0, MaxSkus, "/args/sku_ids"); err != nil {
		return err
	}
	if err := ids(c.EvidenceIDs, 1, MaxEvidence, "/args/evidence_ids"); err != nil {
		return err
	}
	return c.Price.validate(c.SkuIDs)
}

func (r PriceRule) validate(skus []string) error {
	const path = "/args/price"
	ratio, err := kernel.ParseRatio(r.Ratio)
	switch {
	case !slices.Contains(PriceRules, r.Rule):
		return schema(path + "/rule")
	case r.Digits < 0 || r.Digits > MaxPriceDigits:
		return schema(path + "/digits")
	case r.Rule == RuleStated && r.Ratio != "":
		return invalid(path+"/ratio", "A stated price takes no percentage")
	case r.Rule != RuleStated && err != nil:
		return schema(path + "/ratio")
	case r.Rule == RuleResaleMinus && ratio.Complement().Decimal().IsZero():
		return invalid(path+"/ratio", "The whole external price less itself is no price")
	case r.Rule == RuleResaleMinus && len(r.Items) > 0:
		return invalid(path+"/items", "The external price is the order's, never a list")
	case r.Rule != RuleResaleMinus && (len(r.Items) == 0 || len(r.Items) > MaxPriceItems):
		return schema(path + "/items")
	}
	for i, item := range r.Items {
		p := path + "/items/" + strconv.Itoa(i)
		amount, err := kernel.ParseDecimal(item.Amount, kernel.PriceFormat)
		switch {
		case !kernel.ValidIdentifier(item.SkuID):
			return schema(p + "/sku_id")
		case !kernel.ValidIdentifier(item.UnitID):
			return schema(p + "/unit_id")
		case err != nil || amount.Sign() <= 0:
			return schema(p + "/amount")
		case r.Rule == RuleStated && !amount.RoundHalfUp(r.Digits).Equal(amount):
			return invalid(p+"/amount", "A stated price has at most the rule's decimals")
		case len(skus) > 0 && !slices.Contains(skus, item.SkuID):
			return invalid(p+"/sku_id", "The agreement does not cover the SKU")
		case slices.ContainsFunc(r.Items[:i], func(o PriceItem) bool { return o.SkuID == item.SkuID && o.UnitID == item.UnitID }):
			return invalid(p, "The list names the SKU and unit twice")
		}
	}
	return nil
}

// Validate checks the closed contract.
func (c SignAgreement) Validate() error {
	return check(c.IdempotencyKey, "agreement_id", c.AgreementID, c.ExpectedVersion, 1, numbered(c.Version),
		member{"/args/content_sha256", kernel.ValidRequestHash(c.ContentSHA256)})
}

// Validate checks the closed contract.
func (c DeclineAgreement) Validate() error {
	return check(c.IdempotencyKey, "agreement_id", c.AgreementID, c.ExpectedVersion, 1, numbered(c.Version), reason(c.Reason))
}

// Validate checks the closed contract.
func (c EndAgreement) Validate() error {
	_, ok := timestamp(c.EndsAt)
	return check(c.IdempotencyKey, "agreement_id", c.AgreementID, c.ExpectedVersion, 1, member{"/args/ends_at", ok}, reason(c.Reason))
}

// Validate checks the closed contract.
func (c PlaceOrder) Validate() error {
	id := c.InternalOrderID
	if id == "" && c.ExpectedVersion == 0 {
		id = "new" // the server names it
	}
	if err := check(c.IdempotencyKey, "internal_order_id", id, c.ExpectedVersion, 0,
		member{"/args/expected_version", c.InternalOrderID == "" || c.ExpectedVersion > 0},
		member{"/args/agreement_id", kernel.ValidIdentifier(c.AgreementID)}, member{"/args/order_id", kernel.ValidIdentifier(c.OrderID)},
		member{"/args/lines", len(c.Lines) >= 1 && len(c.Lines) <= MaxLines}); err != nil {
		return err
	}
	for i, l := range c.Lines {
		p := "/args/lines/" + strconv.Itoa(i)
		switch {
		case !kernel.ValidIdentifier(l.OrderLineID):
			return schema(p + "/order_line_id")
		case !positive(l.Quantity, kernel.QuantityFormat):
			return schema(p + "/quantity")
		case slices.ContainsFunc(c.Lines[:i], func(o PlacedLine) bool { return o.OrderLineID == l.OrderLineID }):
			return kernel.Reject(kernel.CodeDuplicateLineID, p+"/order_line_id", "")
		}
	}
	return nil
}

// Validate checks the closed contract.
func (c AcceptOrder) Validate() error {
	return check(c.IdempotencyKey, "internal_order_id", c.InternalOrderID, c.ExpectedVersion, 1, numbered(c.Version))
}

// Validate checks the closed contract.
func (c DeclineOrder) Validate() error {
	return check(c.IdempotencyKey, "internal_order_id", c.InternalOrderID, c.ExpectedVersion, 1, numbered(c.Version), reason(c.Reason))
}

// Validate checks the closed contract.
func (c CancelOrder) Validate() error {
	return check(c.IdempotencyKey, "internal_order_id", c.InternalOrderID, c.ExpectedVersion, 1, reason(c.Reason))
}

// Validate checks the closed contract.
func (c BindOrder) Validate() error {
	if err := check(c.IdempotencyKey, "internal_order_id", c.InternalOrderID, c.ExpectedVersion, 1,
		member{"/args/order_id", kernel.ValidIdentifier(c.OrderID)}, member{"/args/lines", len(c.Lines) >= 1 && len(c.Lines) <= MaxLines}); err != nil {
		return err
	}
	for i, l := range c.Lines {
		p := "/args/lines/" + strconv.Itoa(i)
		switch {
		case !kernel.ValidIdentifier(l.LineID):
			return schema(p + "/line_id")
		case !kernel.ValidIdentifier(l.OrderLineID):
			return schema(p + "/order_line_id")
		case slices.ContainsFunc(c.Lines[:i], func(o BoundLine) bool { return o.LineID == l.LineID || o.OrderLineID == l.OrderLineID }):
			return kernel.Reject(kernel.CodeDuplicateLineID, p, "")
		}
	}
	return nil
}

// Validate checks the closed contract.
func (c BindCommitments) Validate() error {
	if err := check(c.IdempotencyKey, "internal_order_id", c.InternalOrderID, c.ExpectedVersion, 1); err != nil {
		return err
	}
	return ids(c.CommitmentIDs, 1, MaxCommitments, "/args/commitment_ids")
}

// Validate checks the closed contract.
func (c StateSettlement) Validate() error {
	if err := check(c.IdempotencyKey, "internal_order_id", c.InternalOrderID, c.ExpectedVersion, 1); err != nil {
		return err
	}
	if err := c.ResultRate.validate("/args/result_rate"); err != nil {
		return err
	}
	return c.AgreementRate.validate("/args/agreement_rate")
}

func (r *ConfigRef) validate(path string) error {
	switch {
	case r == nil:
		return nil
	case r.Kind != KindFXRate:
		return schema(path + "/kind")
	case !kernel.ValidIdentifier(r.ConfigID):
		return schema(path + "/id")
	case r.Revision < 1 || r.Revision > maxVersion:
		return schema(path + "/revision")
	}
	return nil
}

// Validate checks the closed contract.
func (c AcceptDifference) Validate() error {
	_, ok := timestamp(c.Until)
	d := c.Difference
	quantity := func(s string) bool {
		if d.What != DifferenceGoods {
			return s == ""
		}
		_, err := kernel.ParseDecimal(s, kernel.QuantityFormat)
		return err == nil
	}
	return check(c.IdempotencyKey, "internal_order_id", c.InternalOrderID, c.ExpectedVersion, 1,
		member{"/args/difference/what", slices.Contains(DifferenceKinds, d.What)}, member{"/args/difference/document", text(d.Document, 200)},
		member{"/args/difference/line_id", (d.What == DifferenceGoods) == (d.LineID != "") && (d.LineID == "" || kernel.ValidIdentifier(d.LineID))},
		member{"/args/difference/seller_quantity", quantity(d.SellerQuantity)}, member{"/args/difference/buyer_quantity", quantity(d.BuyerQuantity)},
		member{"/args/difference/seller_minor", minorAmount(d.SellerMinor)}, member{"/args/difference/buyer_minor", minorAmount(d.BuyerMinor)},
		reason(c.Reason), member{"/args/until", ok})
}

// Validate checks the closed contract.
func (c ResendMessage) Validate() error {
	return check(c.IdempotencyKey, "message_id", c.MessageID, c.ExpectedVersion, 1)
}
