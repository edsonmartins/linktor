package usecase_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"sync"
)

type mmStore struct {
	mu             sync.Mutex
	objects        map[string][]byte
	types          map[string]string
	fail           bool
	failAt         int
	waitUploadAt   int
	uploads        int
	waitDeleteCtx  bool
	deleteLive     int
	deleteAttempts []string
	deleted        []string
}

func newMMStore() *mmStore {
	return &mmStore{objects: map[string][]byte{}, types: map[string]string{}}
}

type mmSnapshot struct {
	uploads        int
	objects        map[string][]byte
	deleted        []string
	deleteAttempts []string
	deleteLive     int
}

// snap returns a locked copy so tests can assert while detached cleanup
// goroutines are still running (-race safe).
func (s *mmStore) snap() mmSnapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	objects := make(map[string][]byte, len(s.objects))
	for k, v := range s.objects {
		objects[k] = append([]byte(nil), v...)
	}
	return mmSnapshot{
		uploads:        s.uploads,
		objects:        objects,
		deleted:        append([]string(nil), s.deleted...),
		deleteAttempts: append([]string(nil), s.deleteAttempts...),
		deleteLive:     s.deleteLive,
	}
}

func (s *mmStore) Upload(ctx context.Context, key string, data []byte, contentType string) (string, error) {
	s.mu.Lock()
	s.uploads++
	n := s.uploads
	failed := s.fail || (s.failAt > 0 && n == s.failAt)
	blocked := s.waitUploadAt > 0 && n == s.waitUploadAt
	if !failed && !blocked {
		s.objects[key] = append([]byte(nil), data...)
		s.types[key] = contentType
	}
	s.mu.Unlock()
	if blocked {
		<-ctx.Done()
		return "", ctx.Err()
	}
	if failed {
		return "", errors.New("upload failed")
	}
	return "https://api.test/api/v1/media/" + key, nil
}

func (s *mmStore) Delete(ctx context.Context, key string) error {
	s.mu.Lock()
	s.deleteAttempts = append(s.deleteAttempts, key)
	s.mu.Unlock()
	if s.waitDeleteCtx {
		if ctx.Err() == nil {
			s.mu.Lock()
			s.deleteLive++
			s.mu.Unlock()
		}
		<-ctx.Done()
		return ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.objects, key)
	delete(s.types, key)
	s.deleted = append(s.deleted, key)
	return nil
}

func (s *mmStore) GetURL(_ context.Context, key string) (string, error) {
	return "https://api.test/api/v1/media/" + key, nil
}

func (s *mmStore) Open(_ context.Context, key string) (io.ReadCloser, string, int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	data, ok := s.objects[key]
	if !ok {
		return nil, "", 0, errors.New("not found")
	}
	return io.NopCloser(bytes.NewReader(data)), s.types[key], int64(len(data)), nil
}
