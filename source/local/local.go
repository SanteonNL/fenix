// Package local registers the "local" source type for other modules that load
// FENIX sources through github.com/SanteonNL/fenix/config. Import it for its
// side effect only:
//
//	_ "github.com/SanteonNL/fenix/source/local"
package local

import _ "github.com/SanteonNL/fenix/internal/source/local" // registers the source type in init
