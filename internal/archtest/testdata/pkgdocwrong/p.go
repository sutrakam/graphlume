// Plants a package comment that does not begin "Package pkgdocwrong".
package pkgdocwrong // want

// X is here so the package is not empty.
const X = 1
