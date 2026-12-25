package coal

import (
	"context"
	"math/rand/v2"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestReconcile(t *testing.T) {
	withTester(t, func(t *testing.T, tester *Tester) {
		time.Sleep(10 * time.Millisecond)

		post := &postModel{
			Base:  B(),
			Title: "foo",
		}

		open := make(chan struct{})
		done := make(chan struct{})

		stream := Reconcile(tester.Store, &postModel{}, func() {
			close(open)
		}, func(model Model) {
			assert.Equal(t, post.ID(), model.ID())
			assert.Equal(t, "foo", model.(*postModel).Title)
		}, func(model Model) {
			assert.Equal(t, post.ID(), model.ID())
			assert.Equal(t, "bar", model.(*postModel).Title)
		}, func(id ID) {
			assert.Equal(t, post.ID(), id)
			close(done)
		}, func(err error) {
			panic(err)
		})

		<-open

		tester.Insert(post)

		post.Title = "bar"
		tester.Replace(post)

		tester.Delete(post)

		<-done

		stream.Close()
	})
}

func TestReconcileConcurrentWrites(t *testing.T) {
	withTester(t, func(t *testing.T, tester *Tester) {
		// ensure collection
		tester.Insert(&postModel{
			Title: "foo",
		})

		for i := 0; i < 3; i++ {
			var mutex sync.Mutex
			var wg sync.WaitGroup

			// insert posts
			inserted := map[ID]bool{}
			for j := 0; j < 4; j++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					for k := 0; k < 10; k++ {
						post := &postModel{
							Base:  B(),
							Title: "foo",
						}
						err := tester.Store.T(nil, false, func(ctx context.Context) error {
							return tester.Store.M(post).Insert(ctx, post)
						})
						assert.NoError(t, err)
						mutex.Lock()
						inserted[post.ID()] = true
						mutex.Unlock()
					}
				}()
			}

			// open streams while posts are inserted
			streams := make([]*Stream, 10)
			received := make([]map[ID]bool, len(streams))
			for j := range streams {
				received[j] = map[ID]bool{}
				wg.Add(1)
				go func() {
					defer wg.Done()
					time.Sleep(rand.N(40 * time.Millisecond))
					loaded := make(chan struct{})
					receive := func(model Model) {
						mutex.Lock()
						received[j][model.ID()] = true
						mutex.Unlock()
					}
					streams[j] = Reconcile(tester.Store, &postModel{}, func() {
						close(loaded)
					}, receive, receive, nil, func(err error) {
						panic(err)
					})
					<-loaded
				}()
			}
			wg.Wait()

			// every post must have been loaded or streamed
			missing := func() int {
				mutex.Lock()
				defer mutex.Unlock()
				var num int
				for id := range inserted {
					for j := range received {
						if !received[j][id] {
							num++
						}
					}
				}
				return num
			}
			for start := time.Now(); missing() > 0 && time.Since(start) < 2*time.Second; {
				time.Sleep(10 * time.Millisecond)
			}
			assert.Zero(t, missing())

			for _, stream := range streams {
				stream.Close()
			}
		}
	})
}
