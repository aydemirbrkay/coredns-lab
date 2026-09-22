package sorgukaydi

import (
	"context"

	"github.com/aydemirbrkay/coredns-lab/redis"
)

type queryContext struct {
	domain     string
	istemci_ip string
	kategori   string
	platform   string
}

func CreateQueryContext(ctx context.Context, redis redis.Istemci, alanadi, istemci_ip string) queryContext {
	queryctx := queryContext{domain: alanadi, istemci_ip: istemci_ip}

	if redis != nil {
		if kayit, bulundu := redis.Ara(ctx, alanadi); bulundu {
			queryctx.kategori = kayit.Kategori
			queryctx.platform = kayit.Platform
		}
	}
	return queryctx
}
