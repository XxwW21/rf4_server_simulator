package accountauth

import "regexp"

var usernamePattern = regexp.MustCompile(`^[a-zA-Z0-9_.-]{3,32}$`)

// ValidUsername reports whether username follows the game account naming rules.
func ValidUsername(username string) bool {
	return usernamePattern.MatchString(username)
}
