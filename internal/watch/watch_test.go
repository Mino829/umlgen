package watch

import (
	"context"
	"errors"
	"maps"
	"reflect"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

// watchConsumer drives Run with inputs the test edits between advances.
// synctest.Wait orders Run's callbacks before the test inspects their results,
// but a fake-clock wakeup does not order the test's edits before Run's next
// callback, so mu guards every field shared with Run. Run reads the lent
// snapshot after mu is released; the test edits it only after synctest.Wait,
// which orders those reads first.
type watchConsumer struct {
	mu           sync.Mutex
	snapshot     Snapshot
	observeError error
	generate     func(context.Context) error
	generations  []Snapshot
	reports      []error

	cancel context.CancelFunc
	result chan error
}

func startConsumer(opts Options, snapshot Snapshot) *watchConsumer {
	consumer := &watchConsumer{snapshot: snapshot}
	consumer.start(opts)
	return consumer
}

// start runs Run in the current bubble and waits for its first observation.
func (consumer *watchConsumer) start(opts Options) {
	ctx, cancel := context.WithCancel(context.Background())
	consumer.cancel, consumer.result = cancel, make(chan error, 1)
	go func() {
		consumer.result <- Run(ctx, opts, func() (Snapshot, error) {
			consumer.mu.Lock()
			defer consumer.mu.Unlock()
			return consumer.snapshot, consumer.observeError
		}, func(ctx context.Context) error {
			consumer.mu.Lock()
			consumer.generations = append(consumer.generations, maps.Clone(consumer.snapshot))
			generate := consumer.generate
			consumer.mu.Unlock()
			if generate != nil {
				return generate(ctx)
			}
			return nil
		}, func(err error) {
			consumer.mu.Lock()
			defer consumer.mu.Unlock()
			consumer.reports = append(consumer.reports, err)
		})
	}()
	synctest.Wait()
}

// setInput and removeInput edit the lent snapshot in place, as an observer
// reusing its map would; replaceInputs lends a new map.
func (consumer *watchConsumer) setInput(path string, value [32]byte) {
	consumer.mu.Lock()
	defer consumer.mu.Unlock()
	consumer.snapshot[path] = value
}

func (consumer *watchConsumer) removeInput(path string) {
	consumer.mu.Lock()
	defer consumer.mu.Unlock()
	delete(consumer.snapshot, path)
}

func (consumer *watchConsumer) replaceInputs(snapshot Snapshot) {
	consumer.mu.Lock()
	defer consumer.mu.Unlock()
	consumer.snapshot = snapshot
}

func (consumer *watchConsumer) setObserveError(err error) {
	consumer.mu.Lock()
	defer consumer.mu.Unlock()
	consumer.observeError = err
}

// setGenerate replaces the generation outcome; nil succeeds.
func (consumer *watchConsumer) setGenerate(generate func(context.Context) error) {
	consumer.mu.Lock()
	defer consumer.mu.Unlock()
	consumer.generate = generate
}

// generated and reported return Run's results so far. Run only appends, so the
// returned prefixes stay stable without copying.
func (consumer *watchConsumer) generated() []Snapshot {
	consumer.mu.Lock()
	defer consumer.mu.Unlock()
	return consumer.generations
}

func (consumer *watchConsumer) reported() []error {
	consumer.mu.Lock()
	defer consumer.mu.Unlock()
	return consumer.reports
}

func (consumer *watchConsumer) stop(t *testing.T) {
	t.Helper()
	consumer.cancel()
	synctest.Wait()
	if err := <-consumer.result; !errors.Is(err, context.Canceled) {
		t.Errorf("Run cancellation = %v, want context.Canceled", err)
	}
}

func advance(d time.Duration) {
	time.Sleep(d)
	synctest.Wait()
}

func digest(value byte) [32]byte {
	return [32]byte{value}
}

func TestRunComparesContentAndMembershipWithoutInitialGeneration(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		consumer := startConsumer(Options{Interval: time.Second}, Snapshot{"/source.go": digest(1)})
		defer consumer.stop(t)
		advance(5 * time.Second)
		if len(consumer.generated()) != 0 {
			t.Fatal("unchanged initial inputs generated output")
		}

		// Reuse the same borrowed map to ensure retained snapshots are isolated.
		consumer.setInput("/source.go", digest(2))
		advance(time.Second)
		consumer.setInput("/optional", [32]byte{})
		advance(time.Second)
		consumer.removeInput("/source.go")
		consumer.setInput("/renamed.go", digest(2))
		advance(time.Second)
		consumer.removeInput("/optional")
		advance(time.Second)
		consumer.replaceInputs(Snapshot{})
		advance(time.Second)

		want := []Snapshot{
			{"/source.go": digest(2)},
			{"/source.go": digest(2), "/optional": {}},
			{"/renamed.go": digest(2), "/optional": {}},
			{"/renamed.go": digest(2)},
			{},
		}
		if !reflect.DeepEqual(consumer.generated(), want) {
			t.Fatalf("generations = %#v, want %#v", consumer.generated(), want)
		}
		advance(3 * time.Second)
		if len(consumer.generated()) != len(want) || len(consumer.reported()) != 0 {
			t.Fatalf("unchanged empty scope retried or reported: generations=%d reports=%v", len(consumer.generated()), consumer.reported())
		}
	})
}

func TestRunDebouncesFromLastObservedChange(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		consumer := startConsumer(Options{Interval: 10 * time.Millisecond, Debounce: 55 * time.Millisecond}, Snapshot{"/source.go": digest(1)})
		defer consumer.stop(t)
		consumer.setInput("/source.go", digest(2))
		advance(10 * time.Millisecond)
		advance(30 * time.Millisecond)
		consumer.setInput("/source.go", digest(3))
		advance(10 * time.Millisecond)
		advance(54 * time.Millisecond)
		if len(consumer.generated()) != 0 {
			t.Fatal("generated before the last change settled")
		}
		advance(time.Millisecond)
		if len(consumer.generated()) != 1 || consumer.generated()[0]["/source.go"] != digest(3) {
			t.Fatalf("settled generations = %#v", consumer.generated())
		}
		advance(time.Second)
		if len(consumer.generated()) != 1 {
			t.Fatal("settled input generated more than once")
		}
	})
}

func TestRunCoalescesChangesDuringGeneration(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		consumer := startConsumer(Options{Interval: 10 * time.Millisecond, Debounce: 20 * time.Millisecond}, Snapshot{"/source.go": digest(1)})
		defer consumer.stop(t)
		release := make(chan struct{})
		consumer.setGenerate(func(ctx context.Context) error {
			if len(consumer.generated()) == 1 {
				select {
				case <-release:
				case <-ctx.Done():
					return ctx.Err()
				}
				return errors.New("generation failed while inputs changed")
			}
			return nil
		})
		consumer.setInput("/source.go", digest(2))
		advance(30 * time.Millisecond)
		if len(consumer.generated()) != 1 {
			t.Fatalf("initial changed generation count = %d", len(consumer.generated()))
		}
		consumer.setInput("/source.go", digest(3))
		advance(time.Second)
		consumer.setInput("/source.go", digest(4))
		advance(time.Second)
		if len(consumer.generated()) != 1 {
			t.Fatal("generation overlapped a blocked predecessor")
		}
		close(release)
		synctest.Wait()
		advance(19 * time.Millisecond)
		if len(consumer.generated()) != 1 {
			t.Fatal("busy changes did not receive a trailing debounce")
		}
		advance(time.Millisecond)
		if len(consumer.generated()) != 2 || consumer.generated()[1]["/source.go"] != digest(4) {
			t.Fatalf("busy changes were not coalesced into the newest input: %#v", consumer.generated())
		}
		if len(consumer.reported()) != 1 {
			t.Fatalf("busy failure was not reported once: %v", consumer.reported())
		}
	})
}

func TestRunFailedGenerationNeedsNewInput(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		consumer := startConsumer(Options{Interval: time.Second}, Snapshot{"/source.go": digest(1)})
		defer consumer.stop(t)
		failure := errors.New("invalid source")
		consumer.setGenerate(func(context.Context) error { return failure })
		consumer.setInput("/source.go", digest(2))
		advance(time.Second)
		advance(10 * time.Second)
		if len(consumer.generated()) != 1 || len(consumer.reported()) != 1 || !errors.Is(consumer.reported()[0], failure) {
			t.Fatalf("failed input retried or failure lost: generations=%d reports=%v", len(consumer.generated()), consumer.reported())
		}
		consumer.setObserveError(errors.New("configuration temporarily unreadable"))
		advance(2 * time.Second)
		consumer.setObserveError(nil)
		advance(time.Second)
		if len(consumer.generated()) != 1 || len(consumer.reported()) != 2 {
			t.Fatalf("observation recovery retried failed input: generations=%#v reports=%v", consumer.generated(), consumer.reported())
		}
		consumer.setGenerate(nil)
		consumer.setInput("/source.go", digest(3))
		advance(time.Second)
		if len(consumer.generated()) != 2 || consumer.generated()[1]["/source.go"] != digest(3) || len(consumer.reported()) != 2 {
			t.Fatalf("corrected input did not recover: generations=%#v reports=%v", consumer.generated(), consumer.reported())
		}
	})
}

func TestRunUnpublishedGenerationWaitsForValidObservation(t *testing.T) {
	for _, cancelWhileInvalid := range []bool{false, true} {
		name := "recover"
		if cancelWhileInvalid {
			name = "cancel"
		}
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				consumer := startConsumer(Options{Interval: 10 * time.Millisecond, Debounce: 20 * time.Millisecond}, Snapshot{"/source.go": digest(1)})
				defer consumer.stop(t)
				release := make(chan struct{})
				failure := errors.New("invalid configuration after rendering")
				consumer.setGenerate(func(ctx context.Context) error {
					if len(consumer.generated()) == 1 {
						select {
						case <-release:
						case <-ctx.Done():
							return ctx.Err()
						}
						return &ObservationError{Err: failure}
					}
					return nil
				})
				consumer.setInput("/source.go", digest(2))
				advance(30 * time.Millisecond)
				if len(consumer.generated()) != 1 {
					t.Fatalf("changed input did not begin generation: %#v", consumer.generated())
				}

				// The edited source was rendered, but malformed configuration
				// prevented publication and remains unreadable afterward.
				consumer.setObserveError(failure)
				close(release)
				synctest.Wait()
				advance(100 * time.Millisecond)
				if len(consumer.generated()) != 1 || len(consumer.reported()) == 0 {
					t.Fatalf("invalid observation retried or lost its failure: generations=%#v reports=%v", consumer.generated(), consumer.reported())
				}
				for _, err := range consumer.reported() {
					if !errors.Is(err, failure) {
						t.Fatalf("unexpected failure while awaiting recovery: %v", err)
					}
				}
				if cancelWhileInvalid {
					return
				}

				// Restoring the original configuration yields the exact snapshot
				// used by the unpublished attempt, not another input change.
				consumer.setObserveError(nil)
				advance(10 * time.Millisecond)
				want := []Snapshot{
					{"/source.go": digest(2)},
					{"/source.go": digest(2)},
				}
				if !reflect.DeepEqual(consumer.generated(), want) {
					t.Fatalf("valid recovery lost unpublished input: generations=%#v, want %#v", consumer.generated(), want)
				}
				reports := len(consumer.reported())
				advance(100 * time.Millisecond)
				if len(consumer.generated()) != 2 || len(consumer.reported()) != reports {
					t.Fatalf("recovered input retried or reported again: generations=%#v reports=%v", consumer.generated(), consumer.reported())
				}
			})
		})
	}
}

func TestRunObservationErrorsSuppressAndRecover(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		consumer := startConsumer(Options{Interval: time.Second}, Snapshot{"/source.go": digest(1)})
		defer consumer.stop(t)
		consumer.setObserveError(errors.New("unreadable source"))
		consumer.replaceInputs(Snapshot{"/partial.go": digest(2)})
		advance(4 * time.Second)
		if len(consumer.reported()) != 1 || len(consumer.generated()) != 0 {
			t.Fatalf("observation error repeated or replaced stable input: reports=%v generations=%#v", consumer.reported(), consumer.generated())
		}
		consumer.setObserveError(errors.New("invalid configuration"))
		advance(3 * time.Second)
		consumer.setObserveError(errors.New("unreadable source"))
		advance(time.Second)
		if len(consumer.reported()) != 3 {
			t.Fatalf("distinct error transitions reported %d times, want 3", len(consumer.reported()))
		}
		consumer.setObserveError(nil)
		consumer.replaceInputs(Snapshot{"/source.go": digest(1)})
		advance(time.Second)
		if len(consumer.generated()) != 0 {
			t.Fatal("recovery to the previous valid input generated output")
		}
		consumer.setObserveError(errors.New("unreadable source"))
		advance(time.Second)
		if len(consumer.reported()) != 4 {
			t.Fatal("successful recovery did not reset error suppression")
		}
		consumer.setObserveError(nil)
		consumer.setInput("/source.go", digest(3))
		advance(time.Second)
		if len(consumer.generated()) != 1 || consumer.generated()[0]["/source.go"] != digest(3) {
			t.Fatalf("changed recovered input was not generated: %#v", consumer.generated())
		}
	})
}

func TestRunObservationFailurePausesPendingGeneration(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		consumer := startConsumer(Options{Interval: 10 * time.Millisecond, Debounce: 30 * time.Millisecond}, Snapshot{"/source.go": digest(1)})
		defer consumer.stop(t)
		consumer.setInput("/source.go", digest(2))
		advance(10 * time.Millisecond)
		consumer.setObserveError(errors.New("read interrupted"))
		advance(100 * time.Millisecond)
		if len(consumer.generated()) != 0 || len(consumer.reported()) != 1 {
			t.Fatalf("invalid observation allowed pending generation: generations=%d reports=%v", len(consumer.generated()), consumer.reported())
		}
		consumer.setObserveError(nil)
		advance(10 * time.Millisecond)
		if len(consumer.generated()) != 1 || consumer.generated()[0]["/source.go"] != digest(2) {
			t.Fatalf("recovered pending change was lost: %#v", consumer.generated())
		}
	})
}

func TestRunInitialObservationRecoveryOnlyEstablishesBaseline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		consumer := &watchConsumer{snapshot: Snapshot{"/source.go": digest(1)}, observeError: errors.New("initial read failed")}
		consumer.start(Options{Interval: time.Second})
		defer consumer.stop(t)
		advance(3 * time.Second)
		consumer.setObserveError(nil)
		advance(time.Second)
		if len(consumer.generated()) != 0 || len(consumer.reported()) != 1 {
			t.Fatalf("initial recovery generated or repeated error: generations=%d reports=%v", len(consumer.generated()), consumer.reported())
		}
		consumer.setInput("/source.go", digest(2))
		advance(time.Second)
		if len(consumer.generated()) != 1 {
			t.Fatal("post-recovery input change was not generated")
		}
	})
}

func TestRunCancellationStopsPendingAndBusyGeneration(t *testing.T) {
	for _, busy := range []bool{false, true} {
		name := "pending"
		if busy {
			name = "busy"
		}
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				consumer := startConsumer(Options{Interval: time.Second, Debounce: time.Second}, Snapshot{"/source.go": digest(1)})
				consumer.setGenerate(func(ctx context.Context) error {
					<-ctx.Done()
					return ctx.Err()
				})
				consumer.setInput("/source.go", digest(2))
				advance(time.Second)
				if busy {
					advance(time.Second)
					consumer.setInput("/source.go", digest(3))
				}
				consumer.stop(t)
				wantGenerations := 0
				if busy {
					wantGenerations = 1
				}
				if len(consumer.generated()) != wantGenerations || len(consumer.reported()) != 0 {
					t.Fatalf("cancellation generated or reported failure: generations=%d reports=%v", len(consumer.generated()), consumer.reported())
				}
			})
		})
	}
}

func TestRunRejectsInvalidTimingBeforeCallbacks(t *testing.T) {
	for _, opts := range []Options{
		{},
		{Interval: -time.Second},
		{Interval: time.Second, Debounce: -time.Nanosecond},
	} {
		called := false
		err := Run(context.Background(), opts, func() (Snapshot, error) {
			called = true
			return nil, nil
		}, func(context.Context) error {
			called = true
			return nil
		}, func(error) { called = true })
		if err == nil || called {
			t.Errorf("options %#v: err=%v callbacks called=%v", opts, err, called)
		}
	}
}

func TestRunCanceledContextDoesNotObserve(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	called := false
	err := Run(ctx, Options{Interval: time.Second}, func() (Snapshot, error) {
		called = true
		return nil, nil
	}, func(context.Context) error {
		called = true
		return nil
	}, func(error) { called = true })
	if !errors.Is(err, context.Canceled) || called {
		t.Fatalf("canceled Run: err=%v callbacks called=%v", err, called)
	}
}
