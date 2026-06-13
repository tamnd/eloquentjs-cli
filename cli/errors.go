package cli

import (
	"errors"

	"github.com/tamnd/eloquentjs-cli/eloquentjs"
)

func isNotFound(err error) bool {
	return errors.Is(err, eloquentjs.ErrNotFound)
}
