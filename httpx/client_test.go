package httpx_test

import (
	"context"
	"fmt"
	"sync"
	"testing"

	"github.com/opentoys/pkg/httpx"
)

func TestXxx(t *testing.T) {
	c := httpx.New(httpx.WithLogger(nil))
	resp, e := c.R().Get(context.Background(), "https://mail.163.com/")
	fmt.Println(resp, e)
}

func TestBatch(t *testing.T) {
	var wg sync.WaitGroup
	c := httpx.New(httpx.WithLogger(nil))
	wg.Add(5)
	for i := 0; i < 5; i++ {
		go func() {
			defer wg.Done()
			c := c.R()
			resp, e := c.Get(context.Background(), "https://baidu.com")
			fmt.Println(resp, e)
		}()
	}
	wg.Wait()

	wg.Add(5)
	for i := 0; i < 5; i++ {
		go func() {
			defer wg.Done()
			c := c.R()
			resp, e := c.Get(context.Background(), "https://pay.myscrm.cn")
			fmt.Println(resp, e)
		}()
	}
	wg.Wait()
}
