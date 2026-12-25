package coal

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/bson"
)

func TestStream(t *testing.T) {
	withTester(t, func(t *testing.T, tester *Tester) {
		time.Sleep(100 * time.Millisecond)

		open := make(chan struct{})
		done := make(chan struct{})

		i := 0
		stream := OpenStream(tester.Store, &postModel{}, nil, func(e Event, id ID, model Model, err error, token []byte) error {
			i++

			switch i {
			case 1:
				assert.Zero(t, id)
				assert.Nil(t, model)
				assert.Nil(t, token)

				close(open)
			case 2:
				assert.Equal(t, Created, e)
				assert.NotZero(t, id)
				assert.NotNil(t, model)
				assert.NoError(t, err)
				assert.NotNil(t, token)
			case 3:
				assert.Equal(t, Updated, e)
				assert.NotZero(t, id)
				assert.NotNil(t, model)
				assert.NoError(t, err)
				assert.NotNil(t, token)
			case 4:
				assert.Equal(t, Deleted, e)
				assert.NotZero(t, id)
				assert.Nil(t, model)
				assert.NoError(t, err)
				assert.NotNil(t, token)

				return ErrStop.Wrap()
			case 5:
				assert.Equal(t, Stopped, e)
				assert.Zero(t, id)
				assert.Nil(t, model)
				assert.NoError(t, err)
				assert.NotNil(t, token)

				close(done)
			default:
				panic(e)
			}

			return nil
		})

		<-open

		post := tester.Insert(&postModel{
			Title: "foo",
		}).(*postModel)

		post.Title = "bar"
		tester.Replace(post)
		tester.Delete(post)

		<-done

		stream.Close()
	})
}

func TestStreamIgnoreLock(t *testing.T) {
	withTester(t, func(t *testing.T, tester *Tester) {
		time.Sleep(100 * time.Millisecond)

		open := make(chan struct{})
		done := make(chan struct{})

		i := 0
		stream := OpenStream(tester.Store, &postModel{}, nil, func(e Event, id ID, model Model, err error, token []byte) error {
			i++

			switch i {
			case 1:
				assert.Zero(t, id)
				assert.Nil(t, model)
				assert.Nil(t, token)

				close(open)
			case 2:
				assert.Equal(t, Created, e)
				assert.NotZero(t, id)
				assert.NotNil(t, model)
				assert.NoError(t, err)
				assert.NotNil(t, token)
			case 3:
				assert.Equal(t, Deleted, e)
				assert.NotZero(t, id)
				assert.Nil(t, model)
				assert.NoError(t, err)
				assert.NotNil(t, token)

				return ErrStop.Wrap()
			case 4:
				assert.Equal(t, Stopped, e)
				assert.Zero(t, id)
				assert.Nil(t, model)
				assert.NoError(t, err)
				assert.NotNil(t, token)

				close(done)
			default:
				panic(e)
			}

			return nil
		})

		<-open

		post := tester.Insert(&postModel{
			Title: "foo",
		}).(*postModel)

		err := tester.Store.T(nil, false, func(ctx context.Context) error {
			_, err := tester.Store.M(&postModel{}).Find(ctx, post, post.ID(), true)
			return err
		})
		assert.NoError(t, err)

		tester.Delete(post)

		<-done

		stream.Close()
	})
}

func TestStreamAutoResumption(t *testing.T) {
	withTester(t, func(t *testing.T, tester *Tester) {
		time.Sleep(100 * time.Millisecond)

		open := make(chan struct{})
		kill := make(chan struct{})
		done := make(chan struct{})

		i := 0
		stream := OpenStream(tester.Store, &postModel{}, nil, func(e Event, id ID, model Model, err error, token []byte) error {
			i++

			switch i {
			case 1:
				assert.Equal(t, Opened, e)
				assert.Zero(t, id)
				assert.Nil(t, model)
				assert.NoError(t, err)
				assert.Nil(t, token)

				close(open)
			case 2:
				assert.Equal(t, Created, e)
				assert.NotZero(t, id)
				assert.NotNil(t, model)
				assert.NoError(t, err)
				assert.NotNil(t, token)
			case 3:
				assert.Equal(t, Updated, e)
				assert.NotZero(t, id)
				assert.NotNil(t, model)
				assert.NoError(t, err)
				assert.NotNil(t, token)

				return io.EOF
			case 4:
				assert.Equal(t, Errored, e)
				assert.Zero(t, id)
				assert.Nil(t, model)
				assert.True(t, errors.Is(err, io.EOF))
				assert.NotNil(t, token)
			case 5:
				assert.Equal(t, Resumed, e)
				assert.Zero(t, id)
				assert.Nil(t, model)
				assert.NoError(t, err)
				assert.NotNil(t, token)
			case 6:
				assert.Equal(t, Updated, e)
				assert.NotZero(t, id)
				assert.NotNil(t, model)
				assert.NoError(t, err)
				assert.NotNil(t, token)
			case 7:
				assert.Equal(t, Deleted, e)
				assert.NotZero(t, id)
				assert.Nil(t, model)
				assert.NoError(t, err)
				assert.NotNil(t, token)

				return io.EOF
			case 8:
				assert.Equal(t, Errored, e)
				assert.Zero(t, id)
				assert.Nil(t, model)
				assert.True(t, errors.Is(err, io.EOF))
				assert.NotNil(t, token)
			case 9:
				assert.Equal(t, Resumed, e)
				assert.Zero(t, id)
				assert.Nil(t, model)
				assert.NoError(t, err)
				assert.NotNil(t, token)
			case 10:
				assert.Equal(t, Deleted, e)
				assert.NotZero(t, id)
				assert.Nil(t, model)
				assert.NoError(t, err)
				assert.NotNil(t, token)

				close(kill)
			case 11:
				assert.Equal(t, Stopped, e)
				assert.Zero(t, id)
				assert.Nil(t, model)
				assert.NoError(t, err)
				assert.NotNil(t, token)

				close(done)
			default:
				panic(e)
			}

			return nil
		})

		<-open

		post := tester.Insert(&postModel{
			Title: "foo",
		}).(*postModel)

		post.Title = "bar"
		tester.Replace(post)
		tester.Delete(post)

		<-kill

		stream.Close()

		<-done

		stream.Close()
	})
}

func TestStreamManualResumption(t *testing.T) {
	withTester(t, func(t *testing.T, tester *Tester) {
		time.Sleep(100 * time.Millisecond)

		var resumeToken []byte

		open1 := make(chan struct{})
		done1 := make(chan struct{})

		i := 0
		stream1 := OpenStream(tester.Store, &postModel{}, nil, func(e Event, id ID, model Model, err error, token []byte) error {
			i++

			switch i {
			case 1:
				assert.Equal(t, Opened, e)
				assert.Zero(t, id)
				assert.Nil(t, model)
				assert.NoError(t, err)
				assert.Nil(t, token)

				close(open1)
			case 2:
				assert.Equal(t, Created, e)
				assert.NotZero(t, id)
				assert.NotNil(t, model)
				assert.NotNil(t, token)

				resumeToken = token

				return ErrStop.Wrap()
			case 3:
				assert.Equal(t, Stopped, e)
				assert.Zero(t, id)
				assert.Nil(t, model)
				assert.NoError(t, err)
				assert.Nil(t, token)

				close(done1)
			default:
				panic(e)
			}

			return nil
		})

		<-open1

		post := tester.Insert(&postModel{
			Title: "foo",
		}).(*postModel)

		<-done1

		stream1.Close()

		post.Title = "bar"
		tester.Replace(post)
		tester.Delete(post)

		done2 := make(chan struct{})

		j := 0
		stream2 := OpenStream(tester.Store, &postModel{}, resumeToken, func(e Event, id ID, model Model, err error, token []byte) error {
			j++

			switch j {
			case 1:
				assert.Equal(t, Opened, e)
				assert.Zero(t, id)
				assert.Nil(t, model)
				assert.NoError(t, err)
				assert.NotNil(t, token)
			case 2:
				assert.Equal(t, Updated, e)
				assert.NotZero(t, id)
				assert.NotNil(t, model)
				assert.NotNil(t, token)
			case 3:
				assert.Equal(t, Deleted, e)
				assert.NotZero(t, id)
				assert.Nil(t, model)
				assert.NotNil(t, token)

				return ErrStop.Wrap()
			case 4:
				assert.Equal(t, Stopped, e)
				assert.Zero(t, id)
				assert.Nil(t, model)
				assert.NoError(t, err)
				assert.NotNil(t, token)

				close(done2)
			default:
				panic(e)
			}

			return nil
		})

		<-done2

		stream2.Close()
	})
}

func TestStreamError(t *testing.T) {
	withTester(t, func(t *testing.T, tester *Tester) {
		time.Sleep(100 * time.Millisecond)

		done := make(chan struct{})

		bytes, err := bson.Marshal(map[string]string{"foo": "bar"})
		assert.NoError(t, err)

		var last time.Time
		i := 0
		OpenStream(tester.Store, &postModel{}, bytes, func(e Event, id ID, model Model, err error, token []byte) error {
			i++

			switch i {
			case 1, 2:
				assert.Equal(t, Errored, e)
				assert.Zero(t, id)
				assert.Nil(t, model)
				assert.Error(t, err)
				assert.NotNil(t, token)

				last = time.Now()
			case 3:
				// attempts that keep failing are delayed
				assert.Equal(t, Errored, e)
				assert.Zero(t, id)
				assert.Nil(t, model)
				assert.Error(t, err)
				assert.NotNil(t, token)
				assert.True(t, time.Since(last) >= streamMinDelay)

				return ErrStop.Wrap()
			case 4:
				assert.Equal(t, Stopped, e)
				assert.Zero(t, id)
				assert.Nil(t, model)
				assert.NoError(t, err)
				assert.NotNil(t, token)

				close(done)
			default:
				panic(e)
			}

			return nil
		})

		<-done

		time.Sleep(100 * time.Millisecond)

	})
}

func TestStreamInvalidation(t *testing.T) {
	withTester(t, func(t *testing.T, tester *Tester) {
		time.Sleep(100 * time.Millisecond)

		open := make(chan struct{})
		done := make(chan struct{})

		i := 0
		stream := OpenStream(tester.Store, &postModel{}, nil, func(e Event, id ID, model Model, err error, token []byte) error {
			i++

			switch i {
			case 1:
				assert.Zero(t, id)
				assert.Nil(t, model)
				assert.Nil(t, token)

				close(open)
			case 2:
				assert.Equal(t, Created, e)
				assert.NotZero(t, id)
				assert.NotNil(t, model)
				assert.NoError(t, err)
				assert.NotNil(t, token)
			case 3:
				assert.Equal(t, Errored, e)
				assert.Zero(t, id)
				assert.Nil(t, model)
				assert.True(t, ErrInvalidated.Is(err))
				assert.NotNil(t, token)

				return ErrStop.Wrap()
			case 4:
				assert.Equal(t, Stopped, e)
				assert.Zero(t, id)
				assert.Nil(t, model)
				assert.NoError(t, err)
				assert.NotNil(t, token)

				close(done)
			default:
				panic(e)
			}

			return nil
		})

		<-open

		tester.Insert(&postModel{
			Title: "foo",
		})

		err := tester.Store.C(&postModel{}).Native().Drop(nil)
		if err != nil {
			panic(err)
		}

		<-done

		stream.Close()
	})
}

func TestStreamHistoryLost(t *testing.T) {
	// open a stream with a lost token in a subprocess, which panics
	if os.Getenv("COAL_HISTORY_LOST") == "1" {
		tester := NewTester(mongoStore, modelList...)
		OpenStream(mongoStore, &postModel{}, lostToken(t, tester), func(Event, ID, Model, error, []byte) error {
			return nil
		})
		time.Sleep(10 * time.Second)
		return
	}

	// run subprocess
	cmd := exec.Command(os.Args[0], "-test.run=^TestStreamHistoryLost$")
	cmd.Env = append(os.Environ(), "COAL_HISTORY_LOST=1")
	out, err := cmd.CombinedOutput()

	// check panic
	var exitErr *exec.ExitError
	assert.True(t, errors.As(err, &exitErr), string(out))
	assert.Contains(t, string(out), `coal: stream on "posts" lost its history`)
}

func TestStreamTokenWithoutEvents(t *testing.T) {
	withTester(t, func(t *testing.T, tester *Tester) {
		// lungo provides tokens only with events
		if tester.Store.Lungo() {
			return
		}

		time.Sleep(100 * time.Millisecond)

		open := make(chan struct{})
		done := make(chan struct{})

		stream := OpenStream(tester.Store, &postModel{}, nil, func(e Event, id ID, model Model, err error, token []byte) error {
			switch e {
			case Opened:
				assert.Nil(t, token)
				close(open)
			case Stopped:
				// the token advanced without any event on the collection
				assert.NotNil(t, token)
				close(done)
			default:
				panic(e)
			}

			return nil
		})

		<-open

		// write to another collection while the stream waits
		tester.Insert(&commentModel{
			Message: "foo",
		})
		time.Sleep(1500 * time.Millisecond)

		stream.Close()

		<-done
	})
}

// lostToken returns a resume token of the posts collection with a timestamp
// before the start of the oplog.
func lostToken(t *testing.T, tester *Tester) []byte {
	// watch posts
	cs, err := tester.Store.DB().Collection(GetMeta(&postModel{}).Collection).Watch(context.Background(), []bson.M{})
	assert.NoError(t, err)
	defer cs.Close(context.Background())

	// get a token
	tester.Insert(&postModel{
		Title: "lost",
	})
	assert.True(t, cs.Next(context.Background()))
	var token struct {
		Data string `bson:"_data"`
	}
	assert.NoError(t, bson.Unmarshal(cs.ResumeToken(), &token))

	// replace the timestamp, which follows the leading type byte
	token.Data = token.Data[:2] + "0000000100000001" + token.Data[18:]
	bytes, err := bson.Marshal(token)
	assert.NoError(t, err)

	return bytes
}

func TestStreamCloseWhileOpening(t *testing.T) {
	withTester(t, func(t *testing.T, tester *Tester) {
		for i := 0; i < 50; i++ {
			var stopped bool
			stream := OpenStream(tester.Store, &postModel{}, nil, func(e Event, id ID, model Model, err error, token []byte) error {
				assert.NoError(t, err)
				if e == Stopped {
					stopped = true
				}
				return nil
			})
			time.Sleep(time.Duration(i) * 50 * time.Microsecond)
			stream.Close()
			assert.True(t, stopped)
		}
	})
}
