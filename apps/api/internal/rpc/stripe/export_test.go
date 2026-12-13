package stripe

// Verified is verified, for a test that holds it to the stripe-node vectors.
var Verified = verified

// AutoLink is AttemptAutoLink without the Mux, so a test can give it a cache of its
// own: rpctest serves none.
var AutoLink = (*Service).autoLink
