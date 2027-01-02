// This fixture holds a loopback port and reports when it has bound. The
// quickstart test also runs it as the controller to exercise a real bind error.
package main

import (
	"fmt"
	"net"
	"os"
	"strconv"
)

func serve(address, portFile string) error {
	listener, err := net.Listen("tcp4", address)
	if err != nil {
		return err
	}
	defer listener.Close()
	port := strconv.Itoa(listener.Addr().(*net.TCPAddr).Port)
	if err := os.WriteFile(portFile, []byte(port), 0600); err != nil {
		return err
	}
	for {
		conn, err := listener.Accept()
		if err != nil {
			return err
		}
		conn.Close()
	}
}

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: listener <address> <port-file>")
		os.Exit(2)
	}
	if err := serve(os.Args[1], os.Args[2]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		if markerErr := os.WriteFile(os.Args[2]+".failed", nil, 0600); markerErr != nil {
			fmt.Fprintln(os.Stderr, markerErr)
		}
		os.Exit(1)
	}
}
