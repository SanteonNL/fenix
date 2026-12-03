// Package cibg registers the "cibg" source type for other modules that load
// FENIX sources through github.com/SanteonNL/fenix/config. Import it for its
// side effect only:
//
//	_ "github.com/SanteonNL/fenix/source/cibg"
package cibg

import _ "github.com/SanteonNL/fenix/internal/source/cibg" // registers the source type in init
