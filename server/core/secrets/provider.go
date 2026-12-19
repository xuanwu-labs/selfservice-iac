package secrets

import "github.com/google/wire"

// ProviderSet binds the sealed box constructor (D51). It is a plain
// constructor, so it is registered here rather than at the composition root.
var ProviderSet = wire.NewSet(NewBox)
