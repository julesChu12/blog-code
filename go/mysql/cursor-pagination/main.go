package main

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/go-sql-driver/mysql"
)

func main() {
	dsn := os.Getenv("MYSQL_DSN")
	if dsn == "" {
		log.Fatal("请设置 MYSQL_DSN 并连接独立的示例数据库")
	}

	config, err := mysql.ParseDSN(dsn)
	if err != nil {
		log.Fatal("MYSQL_DSN 格式无效")
	}
	config.ParseTime = true
	config.Loc = time.UTC
	connector, err := mysql.NewConnector(config)
	if err != nil {
		log.Fatalf("open mysql: %v", err)
	}
	db := sql.OpenDB(connector)
	defer db.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := db.PingContext(ctx); err != nil {
		log.Fatalf("ping mysql: %v", err)
	}

	var total int64
	start := time.Now()
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM crm_leads WHERE owner_id = ? AND status = ?", 10086, 2).Scan(&total); err != nil {
		log.Fatalf("count leads: %v", err)
	}
	fmt.Printf("COUNT(*) = %d (took %s)\n\n", total, time.Since(start).Round(time.Microsecond))

	p1, err := QueryLeads(ctx, db, 10086, 2, "", 5)
	if err != nil {
		log.Fatalf("page 1: %v", err)
	}
	printPage("Page 1", p1)
	if !p1.HasMore {
		return
	}

	p2, err := QueryLeads(ctx, db, 10086, 2, p1.NextCursor, 5)
	if err != nil {
		log.Fatalf("page 2: %v", err)
	}
	printPage("Page 2", p2)
}

func printPage(label string, p *PageResult) {
	fmt.Printf("=== %s (has_more=%v, next_cursor=%s) ===\n", label, p.HasMore, p.NextCursor)
	for _, item := range p.Items {
		fmt.Printf("  id=%d owner=%d status=%d name=%s updated_at=%s\n",
			item.ID, item.OwnerID, item.Status, item.CustomerName, item.UpdatedAt.Format(time.DateTime))
	}
	fmt.Println()
}
