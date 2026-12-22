// Package walk has a function that calls the function it is passed.
package walk

// Each calls f for each word.
func Each(words []string, f func(string)) {
	for _, w := range words {
		f(w)
	}
}

// Send passes Each a function that waits, in a function literal. Nothing
// calls Send.
func Send(words []string) <-chan string {
	c := make(chan string)
	go func() {
		Each(words, func(w string) { c <- w })
		close(c)
	}()
	return c
}
