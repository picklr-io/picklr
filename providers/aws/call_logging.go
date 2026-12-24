package aws

import (
	"context"
	"errors"
	"time"

	awsmiddleware "github.com/aws/aws-sdk-go-v2/aws/middleware"
	"github.com/aws/aws-sdk-go-v2/aws/retry"
	awshttp "github.com/aws/aws-sdk-go-v2/aws/transport/http"
	"github.com/aws/smithy-go/middleware"
	smithyhttp "github.com/aws/smithy-go/transport/http"

	"github.com/picklr-io/picklr/internal/logging"
)

// logAPICalls adds a middleware that logs every AWS API call at debug
// level: service, operation, HTTP status, duration, request ID and how many
// attempts it took. Never bodies: requests and responses hold secrets.
func logAPICalls(stack *middleware.Stack) error {
	return stack.Initialize.Add(middleware.InitializeMiddlewareFunc("PicklrLogAPICalls",
		func(ctx context.Context, in middleware.InitializeInput, next middleware.InitializeHandler) (middleware.InitializeOutput, middleware.Metadata, error) {
			if !logging.IsDebug() {
				return next.HandleInitialize(ctx, in)
			}
			start := time.Now()
			out, md, err := next.HandleInitialize(ctx, in)
			logging.Logger().Debug("aws api call", apiCallAttrs(ctx, md, err, time.Since(start))...)
			return out, md, err
		}), middleware.After)
}

// apiCallAttrs are the log attributes of one finished AWS API call.
func apiCallAttrs(ctx context.Context, md middleware.Metadata, err error, took time.Duration) []any {
	attrs := []any{
		"service", awsmiddleware.GetServiceID(ctx),
		"operation", awsmiddleware.GetOperationName(ctx),
	}
	if status := apiCallStatus(md, err); status != 0 {
		attrs = append(attrs, "status", status)
	}
	attrs = append(attrs, "duration", took.Round(time.Millisecond))
	if id, ok := awsmiddleware.GetRequestIDMetadata(md); ok && id != "" {
		attrs = append(attrs, "request_id", id)
	} else {
		var re *awshttp.ResponseError
		if errors.As(err, &re) && re.ServiceRequestID() != "" {
			attrs = append(attrs, "request_id", re.ServiceRequestID())
		}
	}
	if results, ok := retry.GetAttemptResults(md); ok && len(results.Results) > 1 {
		attrs = append(attrs, "attempts", len(results.Results))
	}
	if err != nil {
		attrs = append(attrs, "error", err)
	}
	return attrs
}

// apiCallStatus is the HTTP status of the call's last response, or 0.
func apiCallStatus(md middleware.Metadata, err error) int {
	var re *awshttp.ResponseError
	if errors.As(err, &re) {
		return re.HTTPStatusCode()
	}
	if resp, ok := awsmiddleware.GetRawResponse(md).(*smithyhttp.Response); ok && resp != nil {
		return resp.StatusCode
	}
	return 0
}
