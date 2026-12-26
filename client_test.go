package fire

import (
	"net/http"
	"testing"

	"github.com/256dpi/jsonapi/v2"
	"github.com/256dpi/serve"
	"github.com/256dpi/xo"
	"github.com/stretchr/testify/assert"

	"github.com/256dpi/fire/coal"
)

func TestClient(t *testing.T) {
	withTester(t, func(t *testing.T, tester *Tester) {
		group := NewGroup(xo.Crash)
		group.Add(&Controller{
			Store: tester.Store,
			Model: &testModel{},
		})

		client := NewClient(jsonapi.NewClientWithClient(jsonapi.ClientConfig{}, &http.Client{
			Transport: serve.Local(group.Endpoint("")),
		}))

		list, doc, err := client.List(&testModel{})
		assert.NoError(t, err)
		assert.Empty(t, list)
		assert.NotNil(t, doc)

		model, doc, err := client.Create(&testModel{
			String: "string",
		})
		assert.NoError(t, err)
		assert.Equal(t, &testModel{
			Base:   *model.GetBase(),
			String: "string",
		}, model)
		assert.NotNil(t, doc)

		list, doc, err = client.List(&testModel{})
		assert.NoError(t, err)
		assert.Equal(t, []coal.Model{
			&testModel{
				Base:   *model.GetBase(),
				String: "string",
			},
		}, list)
		assert.NotNil(t, doc)

		model.(*testModel).Bool = true
		model, doc, err = client.Update(model)
		assert.NoError(t, err)
		assert.Equal(t, &testModel{
			Base:   *model.GetBase(),
			String: "string",
			Bool:   true,
		}, model)
		assert.NotNil(t, doc)

		id := coal.New()
		stale := *model.(*testModel)
		model, doc, err = client.Patch(&stale, jsonapi.Map{
			"string": "patched",
		}, map[string]*jsonapi.Document{
			"opt-one": ToOne("foos", &id),
		})
		assert.NoError(t, err)
		assert.Equal(t, &testModel{
			Base:   *model.GetBase(),
			String: "patched",
			Bool:   true,
			OptOne: &id,
		}, model)
		assert.NotNil(t, doc)

		model, doc, err = client.Patch(&stale, jsonapi.Map{
			"bool": false,
		}, nil)
		assert.NoError(t, err)
		assert.Equal(t, &testModel{
			Base:   *model.GetBase(),
			String: "patched",
			OptOne: &id,
		}, model)
		assert.NotNil(t, doc)

		model, doc, err = client.Patch(&stale, jsonapi.Map{
			"string": "string",
			"bool":   true,
		}, map[string]*jsonapi.Document{
			"opt-one": ToOne("foos", nil),
		})
		assert.NoError(t, err)
		assert.Equal(t, &testModel{
			Base:   *model.GetBase(),
			String: "string",
			Bool:   true,
		}, model)
		assert.NotNil(t, doc)

		_, _, err = client.Patch(&testModel{Base: coal.B(coal.New())}, jsonapi.Map{
			"string": "string",
		}, nil)
		assert.Error(t, err)
		assert.True(t, ErrResourceNotFound.Is(err))

		model, doc, err = client.Find(model)
		assert.NoError(t, err)
		assert.Equal(t, &testModel{
			Base:   *model.GetBase(),
			String: "string",
			Bool:   true,
		}, model)
		assert.NotNil(t, doc)

		err = client.Delete(model)
		assert.NoError(t, err)

		model, doc, err = client.Find(model)
		assert.Error(t, err)
		assert.True(t, ErrResourceNotFound.Is(err))
		assert.Nil(t, model)
		assert.NotNil(t, doc)

		list, doc, err = client.List(&testModel{})
		assert.NoError(t, err)
		assert.Nil(t, list)
		assert.NotNil(t, doc)
	})
}

func TestModelClient(t *testing.T) {
	withTester(t, func(t *testing.T, tester *Tester) {
		group := NewGroup(xo.Crash)
		group.Add(&Controller{
			Store: tester.Store,
			Model: &testModel{},
		})

		client := ClientFor[*testModel](NewClient(jsonapi.NewClientWithClient(jsonapi.ClientConfig{}, &http.Client{
			Transport: serve.Local(group.Endpoint("")),
		})))

		list, doc, err := client.List()
		assert.NoError(t, err)
		assert.Empty(t, list)
		assert.NotNil(t, doc)

		model, doc, err := client.Create(&testModel{
			String: "string",
		})
		assert.NoError(t, err)
		assert.Equal(t, &testModel{
			Base:   *model.GetBase(),
			String: "string",
		}, model)
		assert.NotNil(t, doc)

		list, doc, err = client.List()
		assert.NoError(t, err)
		assert.Equal(t, []*testModel{
			{
				Base:   *model.GetBase(),
				String: "string",
			},
		}, list)
		assert.NotNil(t, doc)

		model.Bool = true
		model, doc, err = client.Update(model)
		assert.NoError(t, err)
		assert.Equal(t, &testModel{
			Base:   *model.GetBase(),
			String: "string",
			Bool:   true,
		}, model)
		assert.NotNil(t, doc)

		id := coal.New()
		model, doc, err = client.Patch(model.ID(), jsonapi.Map{
			"string": "patched",
		}, map[string]*jsonapi.Document{
			"opt-one": ToOne("foos", &id),
		})
		assert.NoError(t, err)
		assert.Equal(t, &testModel{
			Base:   *model.GetBase(),
			String: "patched",
			Bool:   true,
			OptOne: &id,
		}, model)
		assert.NotNil(t, doc)

		model, doc, err = client.Patch(model.ID(), jsonapi.Map{
			"bool": false,
		}, nil)
		assert.NoError(t, err)
		assert.Equal(t, &testModel{
			Base:   *model.GetBase(),
			String: "patched",
			OptOne: &id,
		}, model)
		assert.NotNil(t, doc)

		model, doc, err = client.Patch(model.ID(), jsonapi.Map{
			"string": "string",
			"bool":   true,
		}, map[string]*jsonapi.Document{
			"opt-one": ToOne("foos", nil),
		})
		assert.NoError(t, err)
		assert.Equal(t, &testModel{
			Base:   *model.GetBase(),
			String: "string",
			Bool:   true,
		}, model)
		assert.NotNil(t, doc)

		_, _, err = client.Patch(coal.New(), jsonapi.Map{
			"string": "string",
		}, nil)
		assert.Error(t, err)
		assert.True(t, ErrResourceNotFound.Is(err))

		model, doc, err = client.Find(model.ID())
		assert.NoError(t, err)
		assert.Equal(t, &testModel{
			Base:   *model.GetBase(),
			String: "string",
			Bool:   true,
		}, model)
		assert.NotNil(t, doc)

		err = client.Delete(model.ID())
		assert.NoError(t, err)

		model, doc, err = client.Find(model.ID())
		assert.Error(t, err)
		assert.True(t, ErrResourceNotFound.Is(err))
		assert.Nil(t, model)
		assert.NotNil(t, doc)

		list, doc, err = client.List()
		assert.NoError(t, err)
		assert.Equal(t, []*testModel{}, list)
		assert.NotNil(t, doc)
	})
}
