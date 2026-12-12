package gpu

// Host is everything gpuzap needs from one machine. Every vendor package
// returns one.
type Host interface {
	DeviceLister
	HolderFinder
	Cordoner
	UnitManager
	Locker
	UnitPolicy() UnitPolicy
}
