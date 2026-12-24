package mail

import (
	"bufio"
	"fmt"
	"log"
	"net"
	"strings"
	"testing"
	"time"
)

func TestSendRace(t *testing.T) {
	port := 56666
	port2 := 56667
	timeout := 1 * time.Second

	responses := []string{
		`220 test connected`,
		`250 after helo`,
		`250 after mail from`,
		`250 after rcpt to`,
		`354 after data`,
	}

	startService(port, responses, 5*time.Second)
	startService(port2, responses, 0)

	server := NewSMTPClient()
	server.ConnectTimeout = timeout
	server.SendTimeout = timeout
	server.KeepAlive = false
	server.Host = `127.0.0.1`
	server.Port = port

	smtpClient, err := server.Connect()
	if err != nil {
		log.Fatalf("couldn't connect: %s", err.Error())
	}
	defer smtpClient.Close()

	// create another server in other port to test timeouts
	server.Port = port2
	smtpClient2, err := server.Connect()
	if err != nil {
		log.Fatalf("couldn't connect: %s", err.Error())
	}
	defer smtpClient2.Close()

	msg := NewMSG().
		SetFrom(`foo@bar`).
		AddTo(`rcpt@bar`).
		SetSubject("subject").
		SetBody(TextPlain, "body")

	// the smtpClient2 has not timeout
	err = msg.Send(smtpClient2)
	if err != nil {
		log.Fatalf("couldn't send: %s", err.Error())
	}

	// the smtpClient send to listener with the last response is after SendTimeout, so when this error is returned the test succeed.
	err = msg.Send(smtpClient)
	if err != nil && err.Error() != "Mail Error: SMTP Send timed out" {
		log.Fatalf("couldn't send: %s", err.Error())
	}
}

func startService(port int, responses []string, timeout time.Duration) {
	log.Printf("starting service at %d...\n", port)
	listener, err := net.Listen("tcp", fmt.Sprintf(":%d", port))
	if err != nil {
		log.Fatalf("couldn't listen to port %d: %s", port, err)
	}

	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				log.Fatalf("couldn't listen accept the request in port %d", port)
			}
			go respond(conn, responses, timeout)
		}
	}()
}

func respond(conn net.Conn, responses []string, timeout time.Duration) {
	buf := make([]byte, 1024)
	for _, resp := range responses {
		write(conn, resp)
		n, err := conn.Read(buf)
		if err != nil {
			log.Println("couldn't read data")
			return
		}
		readStr := string(buf[:n])
		log.Printf("READ:%s", string(readStr))
	}

	// if timeout, sleep for that time, otherwise sent a 250 OK
	if timeout > 0 {
		time.Sleep(timeout)
	} else {
		write(conn, "250 OK")
	}

	conn.Close()
	fmt.Print("\n\n")
}

func write(conn net.Conn, command string) {
	log.Printf("WRITE:%s", command)
	conn.Write([]byte(command + "\n"))
}

func TestGetFromPrefersReturnPath(t *testing.T) {
	msg := NewMSG().
		SetFrom("from@example.com").
		SetReturnPath("bounce@example.com")

	if got := msg.GetFrom(); got != "bounce@example.com" {
		t.Fatalf("GetFrom() = %q, want %q", got, "bounce@example.com")
	}
}

func TestSendTimeoutReturnsWhileServerIsStalled(t *testing.T) {
	clientConn, serverConn := net.Pipe()
	defer clientConn.Close()
	defer serverConn.Close()

	// Server: send greeting, respond to EHLO, then stall on MAIL FROM.
	go func() {
		send := func(s string) { serverConn.Write([]byte(s + "\r\n")) }
		send("220 127.0.0.1 ESMTP ready")
		s := bufio.NewScanner(serverConn)
		for s.Scan() {
			line := s.Text()
			if strings.HasPrefix(line, "EHLO") {
				send("250-127.0.0.1")
				send("250 OK")
			} else if strings.HasPrefix(line, "MAIL FROM") {
				time.Sleep(30 * time.Second)
				return
			}
		}
	}()

	c, err := smtpConnect(clientConn, "127.0.0.1", "25", "", EncryptionNone, nil, false)
	if err != nil {
		t.Fatalf("smtpConnect: %v", err)
	}

	client := &SMTPClient{
		Client:      c,
		SendTimeout: 500 * time.Millisecond,
		KeepAlive:   false,
	}

	start := time.Now()
	err = send("a@b.com", []string{"c@d.com"}, "Subject: test\r\n\r\nbody", client)
	elapsed := time.Since(start)

	if elapsed > 5*time.Second {
		t.Errorf("SendTimeout defeated: took %v, expected ~500ms", elapsed)
	}
	if err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Errorf("expected timeout error, got: %v", err)
	}
}
