package resource

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"github.com/go-playground/errors/v5"
)

// RemovesIn reads from a patch request's body how the request is run. asks is true for a
// request with a remove that does not bring the token its question gave
// ("everythingUnder": true and a "token" in its value): it is run by
// Executor.AskDeleteFunc. Any other request is run by Executor.ExecuteFuncWith at level:
// RepeatableRead where every operation is a remove that brings its token, and
// Serializable for any other request and for a body that is not a list of operations,
// which the handler's own loop refuses. It reads the body and leaves it to be read again.
func RemovesIn(r *http.Request) (asks bool, level IsolationLevel, err error) {
	clone, err := CloneRequest(r)
	if err != nil {
		return false, Serializable, errors.Wrap(err, "CloneRequest()")
	}
	operations, ok := operationsIn(clone.Body)
	if !ok {
		return false, Serializable, nil
	}
	removes := len(operations) > 0
	for _, op := range operations {
		if !strings.EqualFold(op.Op, string(OperationDelete)) {
			removes = false

			continue
		}
		if !bringsToken(op.Value) {
			return true, Serializable, nil
		}
	}
	if removes {
		return false, RepeatableRead, nil
	}

	return false, Serializable, nil
}

// operationsIn reads a patch request's body as its list of operations; ok is false where
// it is not one.
func operationsIn(body io.Reader) (operations []patchOperation, ok bool) {
	if json.NewDecoder(body).Decode(&operations) != nil {
		return nil, false
	}

	return operations, true
}

// bringsToken reports whether a remove operation's value says "everythingUnder": true and
// carries a token that is not empty. A remove with no value, or with one that is not an
// object, does not.
func bringsToken(value json.RawMessage) bool {
	var said removeValue
	if json.Unmarshal(value, &said) != nil {
		return false
	}

	return said.EverythingUnder && said.Token != ""
}
