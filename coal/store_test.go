package coal

import (
	"context"
	"io"
	"sync"
	"testing"
	"time"

	"github.com/256dpi/xo"
	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo/options"
)

func TestConnect(t *testing.T) {
	store := MustConnect("mongodb://0.0.0.0/test-fire-coal", xo.Crash)
	assert.NotNil(t, store.Client)

	assert.Equal(t, "posts", store.C(&postModel{}).Native().Name())

	err := store.Close()
	assert.NoError(t, err)

	assert.Panics(t, func() {
		MustConnect("mongodb://0.0.0.0/test-fire-coal?authMechanism=fail", xo.Crash)
	})
}

func TestOpen(t *testing.T) {
	store := MustOpen(nil, "test-fire-coal", xo.Crash)
	assert.NotNil(t, store.Client)

	assert.Equal(t, "posts", store.C(&postModel{}).Native().Name())

	err := store.Close()
	assert.NoError(t, err)
}

func TestStoreLungo(t *testing.T) {
	assert.True(t, lungoStore.Lungo())
	assert.False(t, mongoStore.Lungo())
}

func TestStoreT(t *testing.T) {
	withTester(t, func(t *testing.T, tester *Tester) {
		assert.False(t, HasTransaction(nil))

		ok, tx := GetTransaction(nil)
		assert.False(t, ok)
		assert.Nil(t, tx.Store)

		assert.NoError(t, tester.Store.T(nil, false, func(tc context.Context) error {
			assert.True(t, HasTransaction(tc))

			ok, tx := GetTransaction(tc)
			assert.True(t, ok)
			assert.Equal(t, tester.Store, tx.Store)
			assert.False(t, tx.ReadOnly)

			return nil
		}))

		assert.Error(t, tester.Store.T(nil, false, func(tc context.Context) error {
			assert.True(t, HasTransaction(tc))

			ok, tx := GetTransaction(tc)
			assert.True(t, ok)
			assert.Equal(t, tester.Store, tx.Store)
			assert.False(t, tx.ReadOnly)

			return io.EOF
		}))

		tester.Insert(&postModel{})

		assert.Equal(t, 1, tester.Count(&postModel{}))

		assert.NoError(t, tester.Store.T(nil, false, func(tc context.Context) error {
			assert.True(t, HasTransaction(tc))

			ok, tx := GetTransaction(tc)
			assert.True(t, ok)
			assert.Equal(t, tester.Store, tx.Store)
			assert.False(t, tx.ReadOnly)

			_, err := tester.Store.C(&postModel{}).InsertOne(tc, &postModel{
				Base:  B(),
				Title: "foo",
			})
			return err
		}))

		assert.Equal(t, 2, tester.Count(&postModel{}))

		assert.Error(t, tester.Store.T(nil, false, func(tc context.Context) error {
			assert.True(t, HasTransaction(tc))

			ok, tx := GetTransaction(tc)
			assert.True(t, ok)
			assert.Equal(t, tester.Store, tx.Store)
			assert.False(t, tx.ReadOnly)

			_, err := tester.Store.C(&postModel{}).InsertOne(tc, &postModel{
				Base:  B(),
				Title: "bar",
			})
			if err != nil {
				panic(err)
			}

			return io.EOF
		}))

		assert.Equal(t, 2, tester.Count(&postModel{}))

		assert.NoError(t, tester.Store.T(nil, true, func(tc context.Context) error {
			assert.True(t, HasTransaction(tc))

			ok, tx := GetTransaction(tc)
			assert.True(t, ok)
			assert.Equal(t, tester.Store, tx.Store)
			assert.True(t, tx.ReadOnly)

			_, err := tester.Store.C(&postModel{}).CountDocuments(tc, bson.M{})
			return err
		}))

		assert.Error(t, tester.Store.T(nil, true, func(tc context.Context) error {
			assert.True(t, HasTransaction(tc))

			ok, tx := GetTransaction(tc)
			assert.True(t, ok)
			assert.Equal(t, tester.Store, tx.Store)
			assert.True(t, tx.ReadOnly)

			_, err := tester.Store.C(&postModel{}).DeleteMany(tc, bson.M{})
			return err
		}))

		assert.Equal(t, 2, tester.Count(&postModel{}))

		foreign := mongoStore
		if tester.Store == mongoStore {
			foreign = lungoStore
		}

		err := tester.Store.T(context.WithValue(context.Background(), Transaction{}, Transaction{
			Store: foreign,
		}), false, func(tc context.Context) error {
			return nil
		})
		assert.EqualError(t, err, "unexpected transaction store")
	})
}

func TestStoreRT(t *testing.T) {
	withTester(t, func(t *testing.T, tester *Tester) {
		if tester.Store.Lungo() {
			return
		}

		post := tester.Insert(&postModel{
			Base:  B(),
			Title: "foo",
		}).(*postModel)

		var attempts int
		var wg sync.WaitGroup
		wg.Add(5)
		for i := 0; i < 5; i++ {
			go func() {
				err := tester.Store.RT(nil, 5, func(ctx context.Context) error {
					assert.True(t, HasTransaction(ctx))

					ok, tx := GetTransaction(ctx)
					assert.True(t, ok)
					assert.Equal(t, tester.Store, tx.Store)
					assert.False(t, tx.ReadOnly)

					attempts++
					var p postModel
					_, err := tester.Store.M(&p).Find(ctx, &p, post.ID(), false)
					if err != nil {
						return err
					}
					_, err = tester.Store.M(post).Update(ctx, post, post.ID(), bson.M{
						"$set": bson.M{
							"Title": p.Title + "-bar",
						},
					}, false)
					if err != nil {
						return err
					}
					return nil
				})
				assert.NoError(t, err)
				wg.Done()
			}()
		}
		wg.Wait()
		assert.True(t, attempts > 5)

		tester.Refresh(post)
		assert.Equal(t, "foo-bar-bar-bar-bar-bar", post.Title)
	})
}

func TestStoreCancellation(t *testing.T) {
	withTester(t, func(t *testing.T, tester *Tester) {
		// use another client on mongo, as the transaction is also aborted if its
		// session is taken from the pool and used again
		other := tester.Store
		if !tester.Store.Lungo() {
			other = MustConnect("mongodb://0.0.0.0/test-fire-coal", xo.Crash)
			defer other.Close()
		}

		transactions := map[string]func(context.Context, func(context.Context) error) error{
			"T": func(ctx context.Context, fn func(context.Context) error) error {
				return tester.Store.T(ctx, false, fn)
			},
			"RT": func(ctx context.Context, fn func(context.Context) error) error {
				return tester.Store.RT(ctx, 5, fn)
			},
		}

		outcomes := map[string]func() error{
			"Error": func() error {
				return io.EOF
			},
			"Panic": func() error {
				panic("foo")
			},
			"Commit": func() error {
				return nil
			},
		}

		for name, transaction := range transactions {
			for outcome, finish := range outcomes {
				t.Run(name+"/"+outcome, func(t *testing.T) {
					post := tester.Insert(&postModel{
						Base:  B(),
						Title: "foo",
					}).(*postModel)

					ctx, cancel := context.WithCancel(context.Background())
					defer cancel()

					// change document and cancel context
					run := func() error {
						return transaction(ctx, func(ctx context.Context) error {
							found, err := tester.Store.M(post).Update(ctx, nil, post.ID(), bson.M{
								"$set": bson.M{
									"Title": "bar",
								},
							}, false)
							assert.NoError(t, err)
							assert.True(t, found)

							cancel()

							return finish()
						})
					}
					if outcome == "Panic" {
						assert.PanicsWithValue(t, "foo", func() {
							_ = run()
						})
					} else {
						assert.Error(t, run())
					}

					// the document must be unchanged and not be locked anymore
					err := other.T(nil, false, func(ctx context.Context) error {
						var p postModel
						found, err := other.M(&p).Find(ctx, &p, post.ID(), true)
						assert.True(t, found)
						assert.Equal(t, "foo", p.Title)
						return err
					})
					assert.NoError(t, err)
				})
			}
		}
	})
}

func TestStoreCommitCancellation(t *testing.T) {
	// use a client with a single connection to let the commit wait for it, and
	// another one to check the document from outside
	store := MustConnect("mongodb://0.0.0.0/test-fire-coal?maxPoolSize=1", xo.Crash)
	defer store.Close()
	tester := NewTester(mongoStore, modelList...)
	tester.Clean()

	transactions := map[string]func(context.Context, func(context.Context) error) error{
		"T": func(ctx context.Context, fn func(context.Context) error) error {
			return store.T(ctx, false, fn)
		},
		"RT": func(ctx context.Context, fn func(context.Context) error) error {
			return store.RT(ctx, 5, fn)
		},
	}

	for name, transaction := range transactions {
		t.Run(name, func(t *testing.T) {
			post := tester.Insert(&postModel{
				Base:  B(),
				Title: "foo",
			}).(*postModel)

			// open a stream, which occupies the connection while it waits for
			// changes after the first batch
			stream, err := store.C(&commentModel{}).Native().Watch(nil, bson.A{}, options.ChangeStream().SetMaxAwaitTime(time.Second))
			assert.NoError(t, err)
			defer stream.Close(nil)
			assert.False(t, stream.TryNext(context.Background()))

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			var wg sync.WaitGroup
			defer wg.Wait()

			// change document and cancel context while the commit is waiting
			err = transaction(ctx, func(ctx context.Context) error {
				found, err := store.M(post).Update(ctx, nil, post.ID(), bson.M{
					"$set": bson.M{
						"Title": "bar",
					},
				}, false)
				assert.NoError(t, err)
				assert.True(t, found)

				wg.Add(1)
				go func() {
					defer wg.Done()
					stream.TryNext(context.Background())
				}()
				time.Sleep(100 * time.Millisecond)

				time.AfterFunc(100*time.Millisecond, cancel)

				return nil
			})
			assert.NoError(t, err)
			assert.Error(t, ctx.Err())

			// the document must be changed and not be locked anymore
			err = mongoStore.T(nil, false, func(ctx context.Context) error {
				var p postModel
				found, err := mongoStore.M(&p).Find(ctx, &p, post.ID(), true)
				assert.True(t, found)
				assert.Equal(t, "bar", p.Title)
				return err
			})
			assert.NoError(t, err)
		})
	}
}
