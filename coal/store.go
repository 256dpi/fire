package coal

import (
	"context"
	"errors"
	"math/rand/v2"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/256dpi/lungo"
	"github.com/256dpi/xo"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
	"go.mongodb.org/mongo-driver/mongo/readconcern"
	"go.mongodb.org/mongo-driver/mongo/writeconcern"
	"go.mongodb.org/mongo-driver/x/mongo/driver"

	"github.com/256dpi/fire/stick"
)

const (
	retryMinDelay = 5 * time.Millisecond
	retryMaxDelay = 250 * time.Millisecond
	abortTimeout  = 5 * time.Second
	commitTimeout = 30 * time.Second
)

// MustConnect will call Connect and panic on errors.
func MustConnect(uri string, reporter func(error), opts ...*options.ClientOptions) *Store {
	// connect store
	store, err := Connect(uri, reporter, opts...)
	if err != nil {
		panic(err)
	}

	return store
}

// Connect will connect to the specified database and return a new store. The
// read and write concern is set to majority by default.
//
// In summary, queries may return data that has bas been committed but may not
// be the most recent committed data. Also, long-running cursors on indexed
// fields may return duplicate or missing documents due to the documents moving
// within the index. For operations involving multiple documents a transaction
// must be used to ensure atomicity, consistency and isolation.
func Connect(uri string, reporter func(error), opts ...*options.ClientOptions) (*Store, error) {
	// parse url
	parsedURL, err := url.Parse(uri)
	if err != nil {
		return nil, xo.W(err)
	}

	// get default db
	defaultDB := strings.Trim(parsedURL.Path, "/")

	// prepare options
	opt := options.MergeClientOptions(opts...)
	opt.ApplyURI(uri)
	opt.SetReadConcern(readconcern.Majority())
	opt.SetWriteConcern(writeconcern.New(writeconcern.WMajority()))

	// create client
	client, err := lungo.Connect(nil, opt)
	if err != nil {
		return nil, xo.W(err)
	}

	// ping server
	err = client.Ping(context.Background(), nil)
	if err != nil {
		return nil, xo.W(err)
	}

	return NewStore(client, defaultDB, nil, reporter), nil
}

// MustOpen will call Open and panic on errors.
func MustOpen(store lungo.Store, defaultDB string, reporter func(error)) *Store {
	// open store
	s, err := Open(store, defaultDB, reporter)
	if err != nil {
		panic(err)
	}

	return s
}

// Open will open the database using the provided lungo store. If the store is
// missing an in-memory store will be created.
func Open(store lungo.Store, defaultDB string, reporter func(error)) (*Store, error) {
	// set default memory store
	if store == nil {
		store = lungo.NewMemoryStore()
	}

	// create client
	client, engine, err := lungo.Open(nil, lungo.Options{
		Store:          store,
		ExpireInterval: time.Minute,
		ExpireErrors:   reporter,
	})
	if err != nil {
		return nil, xo.W(err)
	}

	return NewStore(client, defaultDB, engine, reporter), nil
}

// NewStore creates a store that uses the specified client, default database and
// engine. The engine may be nil if no lungo database is used.
func NewStore(client lungo.IClient, defaultDB string, engine *lungo.Engine, reporter func(error)) *Store {
	return &Store{
		client:   client,
		defDB:    defaultDB,
		engine:   engine,
		reporter: reporter,
	}
}

// A Store manages the usage of a database client.
type Store struct {
	client   lungo.IClient
	defDB    string
	engine   *lungo.Engine
	reporter func(error)
	colls    sync.Map
	managers sync.Map
}

// Client returns the client used by this store.
func (s *Store) Client() lungo.IClient {
	return s.client
}

// Lungo returns whether the stores is using a lungo instead of a mongo client.
func (s *Store) Lungo() bool {
	_, ok := s.client.(*lungo.Client)
	return ok
}

// DB returns the database used by this store.
func (s *Store) DB() lungo.IDatabase {
	return s.client.Database(s.defDB)
}

// C will return the collection for the specified model. The collection is just
// a thin wrapper around the driver collection API to integrate tracing. Since
// it does not perform any checks, it is recommended to use the manager to
// perform safe CRUD operations.
func (s *Store) C(model Model) *Collection {
	// get meta
	meta := GetMeta(model)

	// check cache
	val, ok := s.colls.Load(meta)
	if ok {
		return val.(*Collection)
	}

	// create collection
	coll := &Collection{
		coll: s.DB().Collection(meta.Collection),
	}

	// cache collection
	s.colls.Store(meta, coll)

	return coll
}

// M will return the manager for the specified model. The manager will translate
// query documents as well as perform extensive checks before running operations
// to ensure they are as safe as possible.
func (s *Store) M(model Model) *Manager {
	// get meta
	meta := GetMeta(model)

	// check cache
	val, ok := s.managers.Load(meta)
	if ok {
		return val.(*Manager)
	}

	// create manager
	manager := &Manager{
		meta:  meta,
		coll:  s.C(model),
		trans: NewTranslator(model),
	}

	// cache collection
	s.managers.Store(meta, manager)

	return manager
}

// T will create a transaction around the specified callback. If the callback
// returns no error the transaction will be committed. If T itself does not
// return an error the transaction has been committed. The created context must
// be used with all operations that should be included in the transaction. A
// read only transaction will always abort the transaction when done.
//
// A transaction has the effect that the read concern is upgraded to "snapshot"
// which results in isolated and linearizable reads and writes of the data that
// has been committed prior to the start of the transaction:
//
//   - Writes that conflict with other transactional writes will return an error.
//     Non-transactional writes will wait until the transaction has completed.
//   - Reads are not guaranteed to be stable, another transaction may delete or
//     modify the document and also commit concurrently. Therefore, documents that
//     must "survive" the transaction and cause transactional writes to abort,
//     must be locked by changing a field to a new value.
func (s *Store) T(ctx context.Context, readOnly bool, fn func(ctx context.Context) error) error {
	// ensure context
	if ctx == nil {
		ctx = context.Background()
	}

	// check if transaction already exists
	if ok, tx := GetTransaction(ctx); ok {
		if tx.Store != s {
			return xo.F("unexpected transaction store")
		}

		return fn(ctx)
	}

	// trace
	ctx, span := xo.Trace(ctx, "coal/Store.T")
	defer span.End()

	// prepare options
	opts := options.Session().
		SetCausalConsistency(true).
		SetDefaultReadConcern(readconcern.Snapshot())

	// start transaction
	return xo.W(s.client.UseSessionWithOptions(ctx, opts, func(sc lungo.ISessionContext) error {
		// start transaction
		err := sc.StartTransaction()
		if err != nil {
			return xo.W(err)
		}

		// ensure transaction is aborted on errors and panics
		defer func() {
			_ = abortTransaction(sc)
		}()

		// call function
		err = fn(context.WithValue(sc, Transaction{}, Transaction{
			Store:    s,
			ReadOnly: readOnly,
		}))
		if err != nil {
			return xo.W(err)
		}

		// abort or commit transaction
		if readOnly {
			err = abortTransaction(sc)
		} else {
			err = commitTransaction(sc)
		}
		if err != nil {
			return xo.W(err)
		}

		return nil
	}))
}

// RT will create a transaction around the specified callback and retry the
// transaction on transient errors up to the specified amount of attempts. See T
// for details on other transactional behaviours.
//
// The attempts are separated by a short random and increasing delay, as only
// one of the transactions that write the same document succeeds at a time. If
// all attempts have been used, the last error is returned which can be checked
// using IsTransient.
func (s *Store) RT(ctx context.Context, maxAttempts int, fn func(ctx context.Context) error) error {
	// ensure context
	if ctx == nil {
		ctx = context.Background()
	}

	// prevent nested transactions
	if HasTransaction(ctx) {
		return xo.F("nested transaction")
	}

	// trace
	ctx, span := xo.Trace(ctx, "coal/Store.RT")
	defer span.End()

	// prepare options
	opts := options.Session().
		SetCausalConsistency(true).
		SetDefaultReadConcern(readconcern.Snapshot())

	// start transaction
	return xo.W(s.client.UseSessionWithOptions(ctx, opts, func(sc lungo.ISessionContext) error {
		// ensure transaction is aborted on errors and panics
		defer func() {
			_ = abortTransaction(sc)
		}()

		// prepare counter
		var attempts int

		for {
			// increment
			attempts++

			// start transaction
			err := sc.StartTransaction()
			if err != nil {
				return xo.W(err)
			}

			// call function
			err = fn(context.WithValue(sc, Transaction{}, Transaction{
				Store:    s,
				ReadOnly: false,
			}))
			if err != nil {
				// abort transaction
				_ = abortTransaction(sc)

				// handle transient transaction errors
				if attempts < maxAttempts && sc.Err() == nil && IsTransient(err) && retryDelay(sc, attempts) {
					continue
				}

				return xo.W(err)
			}

		Commit:
			// commit transaction
			err = commitTransaction(sc)
			if err != nil {
				// handle unknown commit result error
				if attempts < maxAttempts && sc.Err() == nil && isUnknownCommitResultError(err) {
					attempts++
					goto Commit
				}

				// handle transient transaction errors
				if attempts < maxAttempts && sc.Err() == nil && IsTransient(err) && retryDelay(sc, attempts) {
					continue
				}

				return xo.W(err)
			}

			return nil
		}
	}))
}

// Close will close the store and its associated client.
func (s *Store) Close() error {
	// disconnect client
	err := s.client.Disconnect(context.Background())
	if err != nil {
		return xo.W(err)
	}

	// close engine
	if s.engine != nil {
		s.engine.Close()
	}

	return nil
}

// Transaction describes a transaction.
type Transaction struct {
	Store    *Store
	ReadOnly bool
}

// GetTransaction will return whether the context carries a transaction and the
// store used to create the transaction.
func GetTransaction(ctx context.Context) (bool, Transaction) {
	// check context
	if ctx == nil {
		return false, Transaction{}
	}

	// get value
	val, ok := ctx.Value(Transaction{}).(Transaction)
	if !ok {
		return false, Transaction{}
	}

	return true, val
}

// HasTransaction will return whether the context carries a transaction.
func HasTransaction(ctx context.Context) bool {
	ok, _ := GetTransaction(ctx)
	return ok
}

// IsTransient returns whether the provided error describes a transient
// transaction error (e.g. a write conflict). The whole transaction may be tried
// again if such an error is encountered.
func IsTransient(err error) bool {
	var cmdErr mongo.CommandError
	return errors.As(err, &cmdErr) && cmdErr.HasErrorLabel(driver.TransientTransactionError)
}

// abortTransaction will abort the current transaction, even if the context has
// been cancelled. The server would otherwise not be told about the abort and
// keep the transaction and its locks until it expires (60s by default). It has
// no effect if the transaction has already been committed or aborted.
func abortTransaction(sc lungo.ISessionContext) error {
	// create context
	ctx, cancel := context.WithTimeout(context.WithoutCancel(sc), abortTimeout)
	defer cancel()

	return sc.AbortTransaction(ctx)
}

// commitTransaction will commit the current transaction, unless the context has
// been cancelled. From then on a cancellation is ignored. The driver would
// otherwise consider the transaction committed without having told the server,
// which prevents it from being aborted and keeps its locks until it expires. The
// timeout is generous, as a commit that exceeds it may still go through.
func commitTransaction(sc lungo.ISessionContext) error {
	// check context
	err := sc.Err()
	if err != nil {
		return err
	}

	// create context
	ctx, cancel := context.WithTimeout(context.WithoutCancel(sc), commitTimeout)
	defer cancel()

	return sc.CommitTransaction(ctx)
}

// retryDelay will wait before a transaction is tried again and return whether
// the context is still alive.
func retryDelay(ctx context.Context, attempt int) bool {
	// get delay
	delay := stick.Backoff(retryMinDelay, retryMaxDelay, 2, attempt-1)

	// randomize delay to separate competing transactions
	delay = delay/2 + rand.N(delay/2)

	// await delay
	select {
	case <-time.After(delay):
		return true
	case <-ctx.Done():
		return false
	}
}

func isUnknownCommitResultError(err error) bool {
	var cmdErr mongo.CommandError
	return errors.As(err, &cmdErr) && cmdErr.HasErrorLabel(driver.UnknownTransactionCommitResult) && !cmdErr.IsMaxTimeMSExpiredError()
}
