package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-sql-driver/mysql"
)

func main() {
	dsn := os.Getenv("MYSQL_DSN")
	if dsn == "" {
		dsn = "root:root@tcp(127.0.0.1:3306)/crm?parseTime=true&loc=UTC"
	}

	db, err := sql.Open("mysql", dsn)
	if err != nil {
		log.Fatalf("open mysql: %v", err)
	}
	defer db.Close()
	db.SetMaxOpenConns(20)
	db.SetMaxIdleConns(20)

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	if err := setupTables(ctx, db); err != nil {
		log.Fatalf("setup tables: %v", err)
	}

	fmt.Println("=== 1) 复现交叉持锁死锁 (Error 1213) ===")
	demoDeadlock(ctx, db)

	fmt.Println("\n=== 2) 复现更新丢失 (RR 下先 SELECT 再内存计算 UPDATE) ===")
	demoLostUpdate(ctx, db)

	fmt.Println("\n=== 3) 修复 A：悲观锁 (SELECT ... FOR UPDATE) ===")
	demoPessimisticFix(ctx, db)

	fmt.Println("\n=== 4) 修复 B：原子条件更新 (WHERE id = 1 AND balance >= 100) ===")
	demoAtomicConditionFix(ctx, db)
}

func setupTables(ctx context.Context, db *sql.DB) error {
	stmts := []string{
		`DROP TABLE IF EXISTS tx_accounts`,
		`CREATE TABLE tx_accounts (
			id INT PRIMARY KEY,
			balance INT NOT NULL
		) ENGINE=InnoDB`,
		`INSERT INTO tx_accounts VALUES (1, 1000), (2, 1000)`,
	}
	for _, s := range stmts {
		if _, err := db.ExecContext(ctx, s); err != nil {
			return err
		}
	}
	return nil
}

func resetBalance(ctx context.Context, db *sql.DB, balance int) error {
	_, err := db.ExecContext(ctx, `UPDATE tx_accounts SET balance = ? WHERE id IN (1, 2)`, balance)
	return err
}

func queryBalance(ctx context.Context, db *sql.DB, id int) int {
	var b int
	if err := db.QueryRowContext(ctx, `SELECT balance FROM tx_accounts WHERE id = ?`, id).Scan(&b); err != nil {
		log.Fatalf("query balance: %v", err)
	}
	return b
}

// demoDeadlock triggers a classic cross-lock deadlock: tx1 locks 1->2, tx2 locks 2->1.
func demoDeadlock(ctx context.Context, db *sql.DB) {
	if err := resetBalance(ctx, db, 1000); err != nil {
		log.Fatal(err)
	}

	ready := make(chan struct{}, 2)
	proceed := make(chan struct{})
	var wg sync.WaitGroup

	runTx := func(name string, firstID, secondID int) {
		defer wg.Done()
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			fmt.Printf("  [%s] begin err: %v\n", name, err)
			return
		}
		defer tx.Rollback()

		if _, err := tx.ExecContext(ctx, `UPDATE tx_accounts SET balance = balance - 10 WHERE id = ?`, firstID); err != nil {
			fmt.Printf("  [%s] first update err: %v\n", name, err)
			return
		}
		ready <- struct{}{}
		<-proceed

		if _, err := tx.ExecContext(ctx, `UPDATE tx_accounts SET balance = balance + 10 WHERE id = ?`, secondID); err != nil {
			var myErr *mysql.MySQLError
			if errors.As(err, &myErr) && myErr.Number == 1213 {
				fmt.Printf("  [%s] 触发死锁并被回滚 -> Error %d: %s\n", name, myErr.Number, myErr.Message)
				return
			}
			fmt.Printf("  [%s] second update err: %v\n", name, err)
			return
		}
		if err := tx.Commit(); err != nil {
			fmt.Printf("  [%s] commit err: %v\n", name, err)
			return
		}
		fmt.Printf("  [%s] 提交成功\n", name)
	}

	wg.Add(2)
	go runTx("txA(1->2)", 1, 2)
	go runTx("txB(2->1)", 2, 1)
	<-ready
	<-ready
	close(proceed)
	wg.Wait()
}

// demoLostUpdate runs 10 concurrent read-modify-write deductions without locking.
func demoLostUpdate(ctx context.Context, db *sql.DB) {
	if err := resetBalance(ctx, db, 1000); err != nil {
		log.Fatal(err)
	}

	const workers = 10
	start := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func() {
			defer wg.Done()
			<-start
			tx, err := db.BeginTx(ctx, nil)
			if err != nil {
				return
			}
			defer tx.Rollback()

			var bal int
			if err := tx.QueryRowContext(ctx, `SELECT balance FROM tx_accounts WHERE id = 1`).Scan(&bal); err != nil {
				return
			}
			// Simulate brief app-side processing before write-back.
			time.Sleep(15 * time.Millisecond)
			if _, err := tx.ExecContext(ctx, `UPDATE tx_accounts SET balance = ? WHERE id = 1`, bal-100); err != nil {
				return
			}
			_ = tx.Commit()
		}()
	}
	close(start)
	wg.Wait()
	fmt.Printf("  初始 1000，10 次各扣 100，预期余额=0，实际余额=%d (发生了更新丢失!)\n", queryBalance(ctx, db, 1))
}

// demoPessimisticFix serializes deductions on row id=1 using SELECT ... FOR UPDATE.
func demoPessimisticFix(ctx context.Context, db *sql.DB) {
	if err := resetBalance(ctx, db, 1000); err != nil {
		log.Fatal(err)
	}

	const workers = 15
	var succeeded, rejected atomic.Int32
	start := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func() {
			defer wg.Done()
			<-start
			tx, err := db.BeginTx(ctx, nil)
			if err != nil {
				return
			}
			defer tx.Rollback()

			var bal int
			if err := tx.QueryRowContext(ctx, `SELECT balance FROM tx_accounts WHERE id = 1 FOR UPDATE`).Scan(&bal); err != nil {
				return
			}
			if bal < 100 {
				rejected.Add(1)
				return
			}
			if _, err := tx.ExecContext(ctx, `UPDATE tx_accounts SET balance = ? WHERE id = 1`, bal-100); err != nil {
				return
			}
			if err := tx.Commit(); err == nil {
				succeeded.Add(1)
			}
		}()
	}
	close(start)
	wg.Wait()
	fmt.Printf("  初始 1000，15 协程抢扣 100 -> 成功=%d, 余额不足拒绝=%d, 最终余额=%d\n",
		succeeded.Load(), rejected.Load(), queryBalance(ctx, db, 1))
}

// demoAtomicConditionFix uses a single atomic conditional UPDATE and checks RowsAffected.
func demoAtomicConditionFix(ctx context.Context, db *sql.DB) {
	if err := resetBalance(ctx, db, 1000); err != nil {
		log.Fatal(err)
	}

	const workers = 15
	var succeeded, rejected atomic.Int32
	start := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func() {
			defer wg.Done()
			<-start
			res, err := db.ExecContext(ctx,
				`UPDATE tx_accounts SET balance = balance - 100 WHERE id = 1 AND balance >= 100`)
			if err != nil {
				return
			}
			n, _ := res.RowsAffected()
			if n == 1 {
				succeeded.Add(1)
			} else {
				rejected.Add(1)
			}
		}()
	}
	close(start)
	wg.Wait()
	fmt.Printf("  初始 1000，15 协程抢扣 100 -> 成功=%d, 余额不足拒绝=%d, 最终余额=%d\n",
		succeeded.Load(), rejected.Load(), queryBalance(ctx, db, 1))
}
