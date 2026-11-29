package graphql

import (
	"encoding/json"
	"io"
	"strconv"

	"github.com/alextargov/iot-proj/components/orchestrator/internal/apperrors"
	"github.com/alextargov/iot-proj/components/orchestrator/pkg/scalar"
	"github.com/sirupsen/logrus"
)

// JSON missing godoc
type JSON string

// UnmarshalGQL missing godoc
func (j *JSON) UnmarshalGQL(v interface{}) error {
	val, err := scalar.ConvertToString(v)
	if err != nil {
		return err
	}

	err = json.Unmarshal([]byte(val), new(interface{}))
	if err != nil {
		return apperrors.NewInternalError("JSON input is not a valid JSON")
	}

	*j = JSON(val)
	return nil
}

// MarshalGQL missing godoc
func (j JSON) MarshalGQL(w io.Writer) {
	_, err := io.WriteString(w, strconv.Quote(string(j)))
	if err != nil {
		// The gqlgen Marshaler interface cannot return writer errors. Record
		// the transport failure without logging the potentially sensitive value.
		logrus.WithError(err).Warn("Could not write JSON scalar")
	}
}
