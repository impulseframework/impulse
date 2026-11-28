package resource

import (
	"context"
	"iter"

	"github.com/go-playground/errors/v5"
	"github.com/impulseframework/impulse/accesstypes"
	"github.com/impulseframework/impulse/spxscan/spxapi"
)

var _ Client = (*MockClient)(nil)

// MockClient is a wrapper around the database.
type MockClient struct {
	dbType        DBType
	readOnlyMocks []any
	txnReadMocks  []any
	txnMock       ReadWriteTransaction
	// stores are the file stores by name a committed transaction's released file
	// objects are deleted from, as on the Spanner client.
	stores *fileStores
	// secrets are the secret keys its transactions seal a patch's secret fields with,
	// as on the Spanner client; nil when the client was built with none.
	secrets *SecretKeys
}

// NewMockClient creates a new MockClient for testing resource database interactions.
//
// It uses the following mocks:
// - txnMock: Mocks Buffer calls.
// - readOnlyMocks: Mocks Read/List calls outside a transaction.
// - txnReadMocks: Mocks Read/List calls inside a transaction.
//
// IMPORTANT: For readOnlyMocks and txnReadMocks, provide only one mock per
// resource type (e.g., Read[MyResource]). Multiple calls for the same Resource
// must be configured on that single mock.
//
// WithFileStore and WithNamedFileStore hand it the stores ExecuteFunc deletes released
// file objects from after the function returns, so a test can assert what a patch
// released. WithSecretKeys hands it the keys its transactions seal a patch's secret
// fields with, built from fixed bytes in a test (NewSecretKeys), so what a patch buffers
// is the sealed value and the test can open it.
func NewMockClient(txnMock ReadWriteTransaction, readOnlyMocks, txnReadMocks []any, opts ...ClientOption) *MockClient {
	stores, secrets, _ := applyClientOptions(opts)

	return &MockClient{
		dbType:        SpannerDBType,
		readOnlyMocks: readOnlyMocks,
		txnReadMocks:  txnReadMocks,
		txnMock:       txnMock,
		stores:        stores,
		secrets:       secrets,
	}
}

// secretKeys returns the secret keys the client was built with, nil when it holds none.
func (c *MockClient) secretKeys() *SecretKeys {
	return c.secrets
}

// DBType returns the database type the mock stands in for.
func (c *MockClient) DBType() DBType {
	return c.dbType
}

// FileStore returns the store wired under name, nil when none is.
func (c *MockClient) FileStore(name StoreName) FileStore {
	return c.stores.get(name)
}

// Close closes the database connection.
func (c *MockClient) Close() {
}

// ReadOnlyMocks returns the read-only mocks for the Mock client.
func (c *MockClient) ReadOnlyMocks() []any {
	return c.readOnlyMocks
}

// SpannerReadOnlyTransaction returns a read-only transaction for the Mock client.
func (c *MockClient) SpannerReadOnlyTransaction() spxapi.Querier {
	return nil
}

// ExecuteFunc executes a function within a read-write transaction. As the Spanner
// client's does, it refuses a function that released an object of a store the client
// holds none for, deletes the file objects the function's patches released from their
// stores once the function returns nil, hands the rows the patches wrote to the
// collector ctx carries (CollectTouchedRows), runs what the patches registered for after
// the commit (AfterCommit), and does none of it when it errors. It refuses no delete
// over the rows under the record, as the Spanner client does before its commit: a mock
// holds no rows to count.
func (c *MockClient) ExecuteFunc(ctx context.Context, f func(ctx context.Context, txn ReadWriteTransaction) error) error {
	txn := newMockReadWriteTransaction(c.txnMock, newReleasedKeys(), c.txnReadMocks...).WithSecretKeys(c.secrets)
	if err := f(ctx, txn); err != nil {
		return errors.Wrap(err, "f()")
	}
	if err := refuseUnwiredRelease(c.stores, txn.Released()); err != nil {
		return err
	}

	releaseFiles(ctx, c.stores, txn.Released())
	txn.Committed(ctx)

	return nil
}

// ExecuteFuncWith is ExecuteFunc whatever the level: a mock holds no isolation level.
func (c *MockClient) ExecuteFuncWith(ctx context.Context, _ IsolationLevel, f func(ctx context.Context, txn ReadWriteTransaction) error) error {
	return c.ExecuteFunc(ctx, f)
}

// AskDeleteFunc is ExecuteFunc: a mock holds no rows to ask about.
func (c *MockClient) AskDeleteFunc(ctx context.Context, f func(ctx context.Context, txn ReadWriteTransaction) error) error {
	return c.ExecuteFunc(ctx, f)
}

// ReadOnlyTransaction returns a ReadOnlyTransaction that can be used for multiple reads from the database.
// You must call Close() when the ReadOnlyTransaction is no longer needed to release resources on the server.
func (c *MockClient) ReadOnlyTransaction() ReadOnlyTransactionCloser {
	return c
}

// PostgresReadOnlyTransaction panics because it is not implemented for the MockClient.
func (c *MockClient) PostgresReadOnlyTransaction() any {
	panic("MockClient.PostgresReadOnlyTransaction() should never be called.")
}

var _ ReadWriteTransaction = (*MockReadWriteTransaction)(nil)

// MockReadWriteTransaction represents a database transaction that can be used for both reads and writes.
type MockReadWriteTransaction struct {
	txnReaderMocks []any
	txnMock        ReadWriteTransaction
	released       *releasedKeys
	touchedRows    *touchedRows
	committed      *afterCommit
	// secrets are the secret keys the transaction seals a patch's secret fields with,
	// nil when it holds none.
	secrets *SecretKeys
}

// NewMockReadWriteTransaction creates a new MockReadWriteTransaction. A test whose
// patches set a secret field gives it the secret keys with WithSecretKeys.
func NewMockReadWriteTransaction(mock ReadWriteTransaction, txnReaderMocks ...any) *MockReadWriteTransaction {
	return newMockReadWriteTransaction(mock, newReleasedKeys(), txnReaderMocks...)
}

// newMockReadWriteTransaction wraps the mocks over the record the released file keys
// are noted in; the Mock client's ExecuteFunc reads it back when the function returns.
func newMockReadWriteTransaction(mock ReadWriteTransaction, released *releasedKeys, txnReaderMocks ...any) *MockReadWriteTransaction {
	return &MockReadWriteTransaction{
		txnReaderMocks: txnReaderMocks,
		txnMock:        mock,
		released:       released,
		touchedRows:    newTouchedRows(),
		committed:      newAfterCommit(),
		secrets:        nil,
	}
}

// WithSecretKeys gives the transaction the secret keys it seals a patch's secret fields
// with, and returns the transaction. The Mock client's ExecuteFunc gives a transaction
// its own; this is for one a test builds itself (NewMockReadWriteTransaction).
func (c *MockReadWriteTransaction) WithSecretKeys(keys *SecretKeys) *MockReadWriteTransaction {
	c.secrets = keys

	return c
}

// secretKeys returns the secret keys the transaction seals with, nil when it holds none.
func (c *MockReadWriteTransaction) secretKeys() *SecretKeys {
	return c.secrets
}

// recordAfterCommit notes a function to run once the transaction has committed.
func (c *MockReadWriteTransaction) recordAfterCommit(key any, f func(ctx context.Context)) {
	c.committed.record(key, f)
}

// Committed hands the rows the transaction's patches wrote to the collector ctx carries
// (CollectTouchedRows), then runs what the transaction's writes registered for after the
// commit (AfterCommit), as SpannerReadWriteTransaction.Committed does: for a transaction a
// test builds itself (NewMockReadWriteTransaction); the Mock client's ExecuteFunc makes
// the call once the function returns nil.
func (c *MockReadWriteTransaction) Committed(ctx context.Context) {
	collectTouched(ctx, c.touched())
	c.committed.run(ctx)
}

// DBType returns the database type.
func (c *MockReadWriteTransaction) DBType() DBType {
	return c.txnMock.DBType()
}

// recordReleased notes file keys of one store the transaction's patches let go of.
func (c *MockReadWriteTransaction) recordReleased(store StoreName, keys ...string) {
	c.released.record(store, keys...)
}

// Released returns the file objects the transaction's patches released so far, each
// with its store, as SpannerReadWriteTransaction.Released does.
func (c *MockReadWriteTransaction) Released() []ReleasedKey {
	return c.released.list()
}

// touched returns the rows the transaction's patches wrote so far.
func (c *MockReadWriteTransaction) touched() []touchedRow {
	return c.touchedRows.list()
}

// touchedRow reports whether a patch of this transaction wrote the given patch's row,
// and whether the last such write deleted it, as SpannerReadWriteTransaction.touchedRow does.
func (c *MockReadWriteTransaction) touchedRow(patch PatchSetMetadata) (written, deleted bool) {
	return c.touchedRows.find(patch)
}

// DataChangeEventIndex provides a sequence number for data change events on the same Resource inside the same transaction.
func (c *MockReadWriteTransaction) DataChangeEventIndex(res accesstypes.Resource, rowID string) int {
	return c.txnMock.DataChangeEventIndex(res, rowID)
}

// TxnReadMocks returns the read mocks inside a transaction for the MockReadWriteTransaction.
func (c *MockReadWriteTransaction) TxnReadMocks() []any {
	return c.txnReaderMocks
}

// SpannerReadOnlyTransaction returns a read-only transaction for the MockReadWriteTransaction.
func (c *MockReadWriteTransaction) SpannerReadOnlyTransaction() spxapi.Querier {
	return nil
}

// BufferMap buffers a map of changes to be applied to the database.
func (c *MockReadWriteTransaction) BufferMap(r PatchSetMetadata, p map[string]any) error {
	if err := c.txnMock.BufferMap(r, p); err != nil {
		return errors.Wrap(err, "c.txnMock.BufferMap()")
	}
	c.touchedRows.record(r)

	return nil
}

// BufferStruct buffers a struct of changes to be applied to the database.
func (c *MockReadWriteTransaction) BufferStruct(p PatchSetMetadata) error {
	if err := c.txnMock.BufferStruct(p); err != nil {
		return errors.Wrap(err, "c.txnMock.BufferStruct()")
	}
	c.touchedRows.record(p)

	return nil
}

// PostgresReadOnlyTransaction panics because it is not implemented for the MockReadWriteTransaction.
func (c *MockReadWriteTransaction) PostgresReadOnlyTransaction() any {
	panic("MockReadWriteTransaction.PostgresReadOnlyTransaction() should never be called.")
}

// MockIterSeq2 is used for mocking the iter.Seq2[*Row[Resource], error] type returned by List.
// Each resource is wrapped in the Row envelope. If both err and resource are provided, it will
// yield all elements in resource first and then err
func MockIterSeq2[Resource Resourcer](err error, resource ...*Resource) iter.Seq2[*Row[Resource], error] {
	return func(yield func(*Row[Resource], error) bool) {
		for _, r := range resource {
			if !yield(&Row[Resource]{Data: *r}, nil) {
				return
			}
		}
		if err != nil {
			yield(nil, err)

			return
		}
	}
}
