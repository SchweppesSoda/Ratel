package records

// FrontendImage identifies a possible writer for a discovered protection
// source. An image name cannot identify its profile, owner or native home.
func FrontendImage(name string) SourceKind {
	switch name {
	case "cindy.exe", "cindyglobal.exe", "cindydev.exe", "xdt-maker.exe":
		return Cindy
	case "paseo.exe":
		return Paseo
	case "t3 code.exe", "t3 code (nightly).exe", "t3code.exe":
		return T3
	case "orca.exe", "orcad.exe", "orca-dev.exe", "orca-desktop.exe":
		return Orca
	case "herdr.exe", "herdr-dev.exe", "herdr", "herdr-dev":
		return Herdr
	}
	return ""
}
