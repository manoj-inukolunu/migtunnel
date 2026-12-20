package cmd

import (
	"context"
	markdown "github.com/MichaelMure/go-term-markdown"
	"github.com/spf13/cobra"
	"github.com/thejerf/suture/v4"
	"golang/migtunnel-client/client"
	"golang/migtunnel-client/data"
	"golang/migtunnel-client/db"
	"log"
)

var dbFilePath string
var isLocal bool
var isInsecure bool

var startCmd = &cobra.Command{
	Use:   "start",
	Short: "Starts migtunnel",
	Long:  ``,
	Run: func(cmd *cobra.Command, args []string) {
		result := markdown.Render(usage, 80, 6)
		log.Println(string(result))
		client.InsecureSkipVerify = isInsecure
		localDb := db.NewLocalDb(dbFilePath)
		c := client.NewClient(data.ClientConfig{AdminPort: 1234}, localDb)

		// The admin server is started once. It must not live inside the
		// supervised service, which is restarted whenever the connection to
		// the server is lost, or every restart would try to bind the port again.
		listener, err := c.ListenAdminServer()
		if err != nil {
			cmd.PrintErrln("Could not start admin server: ", err)
			return
		}
		cmd.Printf("Starting Admin Server on %s \n", listener.Addr())
		go func() {
			if err := c.StartAdminServer(listener); err != nil {
				log.Println("Admin server stopped: ", err)
			}
		}()

		supervisor := suture.NewSimple("Client")
		supervisor.Add(&ControlConnection{client: c, localDb: localDb, isLocal: isLocal, cmd: cmd})
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		cmd.PrintErrln(<-supervisor.ServeBackground(ctx))
	},
}

const usage = "Welcome to MigTunnel .\n\nSource code is at `https://github.com/manoj-inukolunu/migtunnel`\n\nTo create a new tunnel\n\nMake a `POST` request to `client://127.0.0.1:1234/create`\nwith the payload\n\n```\n{\n    \"HostName\":\"myhost\",\n    \"TunnelName\":\"TunnelPort Name\",\n    \"localServerPort\":\"3131\"\n}\n\n```\n\nThe endpoint you get is `https://myhost.migtunnel.net`\n\nAll the requests to `https://myhost.migtunnel.net` will now\n\nbe routed to your server running on port `3131`\n\n"

// ControlConnection is the supervised part of the client. Returning an error
// from Serve makes the supervisor restart it with backoff, which reconnects.
type ControlConnection struct {
	client  client.Client
	localDb db.LocalDb
	isLocal bool
	cmd     *cobra.Command
}

func (connection *ControlConnection) Serve(ctx context.Context) error {
	return connection.client.StartControlConnection(connection.localDb, connection.isLocal)
}

func (connection *ControlConnection) Stop() {
	connection.cmd.Println("Stopping Client")
}

func init() {
	rootCmd.AddCommand(startCmd)
	startCmd.Flags().StringVar(&dbFilePath,
		"file", "", "Optional Full File path where db is stored."+
			"If given migtunnel will save requests and responses in sqlite db located at `file`")
	startCmd.Flags().BoolVar(&isLocal, "local", false, "Optional Connect to server running in localhost useful for debugging")
	startCmd.Flags().BoolVar(&isInsecure, "insecure", false,
		"Skip TLS certificate verification when connecting to the migtunnel server. "+
			"Only use this for a server you run yourself with a self-signed certificate.")
}
