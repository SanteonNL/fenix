// Package luscii registers the "luscii" source type for other modules that load
// FENIX sources through github.com/SanteonNL/fenix/config. Import it for its
// side effect only:
//
//	_ "github.com/SanteonNL/fenix/source/luscii"
package luscii

import _ "github.com/SanteonNL/fenix/internal/source/luscii" // registers the source type in init
