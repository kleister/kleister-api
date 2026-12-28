package authn

import (
	"context"
	"fmt"
)

// Authenticator verifies the tokens of all configured issuers. It picks the
// verifier by the unverified iss claim, which is only a hint: the verifier
// checks it against the signed one.
type Authenticator struct {
	verifiers map[string]*Verifier
	order     []string
}

// NewAuthenticator collects the verifiers, one per issuer.
func NewAuthenticator(verifiers ...*Verifier) (*Authenticator, error) {
	a := &Authenticator{verifiers: map[string]*Verifier{}}

	for _, v := range verifiers {
		if _, ok := a.verifiers[v.Issuer()]; ok {
			return nil, fmt.Errorf("the issuer %s is configured twice", v.Issuer())
		}

		a.verifiers[v.Issuer()] = v
		a.order = append(a.order, v.Issuer())
	}

	return a, nil
}

// Issuers lists the issuers in the order they were configured.
func (a *Authenticator) Issuers() []string {
	return append([]string(nil), a.order...)
}

// Verify verifies a token of any of the issuers.
func (a *Authenticator) Verify(ctx context.Context, raw string) (*Claims, error) {
	issuer, ok := IssuerOf(raw)

	if !ok {
		return nil, fmt.Errorf("%w: not a JWT", ErrInvalidToken)
	}

	verifier, ok := a.verifiers[issuer]

	if !ok {
		return nil, ErrUnknownIssuer
	}

	return verifier.Verify(ctx, raw)
}
