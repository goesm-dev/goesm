// Command initeffects imports a package whose variables nothing uses, but
// whose initializers have effects on variables that are used. goesm leaves
// out the initializers it finds without effects (internal/lower/effects.go):
// none of these.
package main

import (
	"fmt"
	"time"

	"programs/initeffects/parts"
)

func main() {
	fmt.Println(parts.Trace)
	fmt.Println(parts.Items(), parts.Numbers, parts.Spare[:3], parts.Table)
	fmt.Println(parts.Log.String())
	fmt.Println(parts.Counter, parts.Once)
	fmt.Println(time.Unix(0, 0).In(parts.Zone), time.Unix(0, 0).In(time.Local))
	fmt.Println(parts.Total, parts.Size, parts.Grid, parts.Start)
	for _, z := range append(parts.Zones, parts.ZoneE, time.UTC, time.FixedZone("", 18000), time.FixedZone("", 21600)) {
		fmt.Printf("%q ", z.String())
	}
	fmt.Println()
}
