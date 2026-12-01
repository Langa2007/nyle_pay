// Package dto contains request/response payloads — ports of com.nyle.nylepay.dto.
package dto

// ApiResponse is the standard envelope for all API responses.
type ApiResponse[T any] struct {
	Success bool   `json:"success"`
	Message string `json:"message"`
	Data    T      `json:"data,omitempty"`
}

// Ok builds a success response.
func Ok[T any](message string, data T) ApiResponse[T] {
	return ApiResponse[T]{Success: true, Message: message, Data: data}
}

// Err builds an error response.
func Err(message string) ApiResponse[any] {
	return ApiResponse[any]{Success: false, Message: message}
}
