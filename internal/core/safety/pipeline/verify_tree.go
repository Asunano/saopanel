package pipeline

// Tree-operation verification: a removed path is gone, a copied destination
// exists, a moved source is gone and the destination exists. Extracted from
// Pipeline.verify when the Explorer's tree ops pushed it past the rule-9
// function budget.

import (
	"fmt"
	"os"
)

// verifyTreeChange reports handled=false for kinds the switch owns and the
// verification error otherwise.
func verifyTreeChange(op Op) (handled bool, err error) {
	switch op.Kind {
	case OpRemove, OpRemoveAll:
		if _, statErr := os.Lstat(op.Path); !os.IsNotExist(statErr) {
			return true, fmt.Errorf("%w: %s still exists", ErrVerify, op.Path)
		}
		return true, nil
	case OpCopyTree:
		if _, statErr := os.Lstat(op.Dest); statErr != nil {
			return true, fmt.Errorf("%w: %s missing after copy", ErrVerify, op.Dest)
		}
		return true, nil
	case OpMove:
		if _, statErr := os.Lstat(op.Path); !os.IsNotExist(statErr) {
			return true, fmt.Errorf("%w: %s still exists after move", ErrVerify, op.Path)
		}
		if _, statErr := os.Lstat(op.Dest); statErr != nil {
			return true, fmt.Errorf("%w: %s missing after move", ErrVerify, op.Dest)
		}
		return true, nil
	default:
		return false, nil
	}
}
