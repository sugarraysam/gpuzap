package gpu

// Host is everything gpuzap needs from one machine. Every vendor package
// returns one.
type Host interface {
	DeviceLister
	HolderFinder
	Cordoner
	UnitManager
	ContainerManager
	Locker
	Inspector
	HolderPolicy() HolderPolicy
}
