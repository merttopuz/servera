package cli

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

// ---- environments -----------------------------------------------------------------------------------

func environmentCmd() *cobra.Command {
	var t targetFlags
	var asJSON, yes bool
	var duplicate string
	c := &cobra.Command{Use: "environment [ENVIRONMENT]", Aliases: []string{"env"}, Short: "Create, delete, list or link environments",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error { // `servera environment NAME` links it
			if len(args) == 0 {
				return cmd.Help()
			}
			return linkEnvironment(cmd, t, args[0])
		}}
	addTargetFlags(c, &t, false)
	list := &cobra.Command{Use: "list", Aliases: []string{"ls"}, Short: "List environments", RunE: func(cmd *cobra.Command, _ []string) error {
		tg, err := resolve(cmd.Context(), t, false)
		if err != nil {
			return err
		}
		envs, err := tg.client.Environments(cmd.Context(), tg.project.ID)
		if err != nil {
			return err
		}
		if asJSON {
			return printJSON(envs)
		}
		for _, e := range envs {
			mark := "  "
			if e.ID == tg.env.ID {
				mark = green("● ")
			}
			if e.Preview != nil {
				fmt.Printf("%s%s  %s\n", mark, e.Name, dim(fmt.Sprintf("#%d %s", e.Preview.Number, e.Preview.Title)))
				continue
			}
			fmt.Println(mark + e.Name)
		}
		return nil
	}}
	newEnv := &cobra.Command{Use: "new NAME", Aliases: []string{"create", "add"}, Short: "Create an environment (optionally duplicating another)", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			tg, err := resolve(cmd.Context(), t, false)
			if err != nil {
				return err
			}
			body := map[string]any{"name": args[0]}
			if duplicate != "" {
				src, err := tg.client.ResolveEnvironment(cmd.Context(), tg.project.ID, duplicate)
				if err != nil {
					return err
				}
				body["from"] = src.ID
			}
			var env Environment
			if err := tg.client.Do(cmd.Context(), http.MethodPost, "/projects/"+tg.project.ID+"/environments", body, &env); err != nil {
				return err
			}
			if asJSON {
				return printJSON(env)
			}
			fmt.Println("Created environment", bold(env.Name))
			return nil
		}}
	newEnv.Flags().StringVarP(&duplicate, "duplicate", "d", "", "Copy services, settings and variables from this environment")
	del := &cobra.Command{Use: "delete NAME", Aliases: []string{"rm", "remove"}, Short: "Delete an environment (databases get a final backup)", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			tg, err := resolve(cmd.Context(), t, false)
			if err != nil {
				return err
			}
			env, err := tg.client.ResolveEnvironment(cmd.Context(), tg.project.ID, args[0])
			if err != nil {
				return err
			}
			if err := confirm("Delete environment "+env.Name+" and stop its services?", yes); err != nil {
				return err
			}
			if err := tg.client.Do(cmd.Context(), http.MethodDelete, "/projects/"+tg.project.ID+"/environments/"+env.ID, map[string]string{"confirmName": env.Name}, nil); err != nil {
				return err
			}
			fmt.Println("Deleted environment", env.Name)
			return nil
		}}
	link := &cobra.Command{Use: "link NAME", Short: "Link this directory to an environment", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error { return linkEnvironment(cmd, t, args[0]) }}
	for _, sc := range []*cobra.Command{list, newEnv, del, link} {
		sc.Flags().BoolVar(&asJSON, "json", false, "Output in JSON format")
	}
	del.Flags().BoolVarP(&yes, "yes", "y", false, "Skip confirmation")
	c.AddCommand(list, newEnv, del, link)
	return c
}

func linkEnvironment(cmd *cobra.Command, t targetFlags, name string) error {
	tg, err := resolve(cmd.Context(), t, false)
	if err != nil {
		return err
	}
	env, err := tg.client.ResolveEnvironment(cmd.Context(), tg.project.ID, name)
	if err != nil {
		return err
	}
	if err := saveLink(tg.cfg, Link{ProjectID: tg.project.ID, ProjectName: tg.project.Name, EnvironmentID: env.ID, EnvironmentName: env.Name}); err != nil {
		return err
	}
	fmt.Println("Linked environment", bold(env.Name))
	return nil
}

// ---- services ----------------------------------------------------------------------------------------

func serviceCmd() *cobra.Command {
	var t targetFlags
	var asJSON, yes bool
	c := &cobra.Command{Use: "service [SERVICE]", Short: "Manage services", Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				return cmd.Help()
			}
			return linkService(cmd, t, args[0])
		}}
	addTargetFlags(c, &t, false)
	list := &cobra.Command{Use: "list", Aliases: []string{"ls"}, Short: "List services in the environment", RunE: func(cmd *cobra.Command, _ []string) error {
		tg, err := resolve(cmd.Context(), t, false)
		if err != nil {
			return err
		}
		svcs, err := tg.client.Canvas(cmd.Context(), tg.project.ID, tg.env.ID)
		if err != nil {
			return err
		}
		if asJSON {
			out := make([]Service, 0, len(svcs))
			for _, s := range svcs {
				out = append(out, s.Service)
			}
			return printJSON(out)
		}
		rows := [][]string{{dim("NAME"), dim("KIND"), dim("ID")}}
		for _, s := range svcs {
			kind := s.Service.Kind
			if s.Service.Template != "" {
				kind = s.Service.Template
			}
			rows = append(rows, []string{s.Service.Name, kind, dim(s.Service.ID)})
		}
		table(rows)
		return nil
	}}
	link := &cobra.Command{Use: "link SERVICE", Short: "Link a service to this directory", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error { return linkService(cmd, t, args[0]) }}
	var st targetFlags
	del := &cobra.Command{Use: "delete", Aliases: []string{"remove", "rm"}, Short: "Delete a service (databases get a final backup)", RunE: func(cmd *cobra.Command, _ []string) error {
		tg, err := resolve(cmd.Context(), st, true)
		if err != nil {
			return err
		}
		if err := confirm("Delete service "+tg.service.Service.Name+"?", yes); err != nil {
			return err
		}
		if err := tg.client.Do(cmd.Context(), http.MethodDelete, "/services/"+tg.service.Service.ID, map[string]string{"confirmName": tg.service.Service.Name}, nil); err != nil {
			return err
		}
		if asJSON {
			return printJSON(map[string]string{"deleted": tg.service.Service.ID})
		}
		fmt.Println("Deleted", tg.service.Service.Name)
		return nil
	}}
	addTargetFlags(del, &st, true)
	del.Flags().BoolVarP(&yes, "yes", "y", false, "Skip confirmation")
	status := &cobra.Command{Use: "status", Short: "Show deployment status for services", RunE: statusCmd().RunE}
	var repo, branch, image string
	var source = &cobra.Command{Use: "source", Short: "Connect a service to a repository or image"}
	connect := &cobra.Command{Use: "connect", Short: "Connect a repository (--repo) or image (--image)", RunE: func(cmd *cobra.Command, _ []string) error {
		tg, err := resolve(cmd.Context(), st, true)
		if err != nil {
			return err
		}
		var cfg map[string]any
		if err := tg.client.Do(cmd.Context(), http.MethodGet, "/services/"+tg.service.Service.ID+"/config"+tg.envQ(), nil, &cfg); err != nil {
			return err
		}
		switch {
		case repo != "":
			cfg["source"] = map[string]any{"type": "repo", "repo": repo, "branch": branch, "autoDeploy": true}
		case image != "":
			cfg["source"] = map[string]any{"type": "image", "image": image}
		default:
			return errors.New("pass --repo or --image")
		}
		if err := tg.client.Do(cmd.Context(), http.MethodPut, "/services/"+tg.service.Service.ID+"/config"+tg.envQ(), cfg, nil); err != nil {
			return err
		}
		fmt.Println("Source connected. Deploy with `servera redeploy --from-source`.")
		return nil
	}}
	addTargetFlags(connect, &st, true)
	connect.Flags().StringVar(&repo, "repo", "", "Repository: GitHub owner/name, or the clone URL of any Git server")
	connect.Flags().StringVar(&branch, "branch", "", "Branch (defaults to the repository's default branch)")
	connect.Flags().StringVar(&image, "image", "", "Docker image")
	source.AddCommand(connect)
	list.Flags().BoolVar(&asJSON, "json", false, "Output in JSON format")
	del.Flags().BoolVar(&asJSON, "json", false, "Output in JSON format")
	c.AddCommand(list, link, del, status, source, redeployCmd(), restartCmd(), logsCmd(), scaleCmd(), serviceFilesCmd())
	return c
}

func linkService(cmd *cobra.Command, t targetFlags, ref string) error {
	tg, err := resolve(cmd.Context(), t, false)
	if err != nil {
		return err
	}
	s, err := tg.client.ResolveService(cmd.Context(), tg.project.ID, tg.env.ID, ref)
	if err != nil {
		return err
	}
	if err := saveLink(tg.cfg, Link{ProjectID: tg.project.ID, ProjectName: tg.project.Name, EnvironmentID: tg.env.ID, EnvironmentName: tg.env.Name,
		ServiceID: s.Service.ID, ServiceName: s.Service.Name}); err != nil {
		return err
	}
	fmt.Println("Linked service", bold(s.Service.Name))
	return nil
}

func addCmd() *cobra.Command {
	var t targetFlags
	var database, name, repo, branch, image, stack string
	var vars []string
	var asJSON bool
	c := &cobra.Command{Use: "add", Short: "Add a service: a database (-d), a repository (-r), an image (-i) or a template's services (-t)", RunE: func(cmd *cobra.Command, _ []string) error {
		tg, err := resolve(cmd.Context(), t, false)
		if err != nil {
			return err
		}
		if stack != "" {
			return addStack(cmd.Context(), tg, stack, asJSON)
		}
		body := map[string]any{"name": name}
		switch {
		case database != "":
			body["template"] = map[string]string{"postgres": "postgres", "postgresql": "postgres", "redis": "valkey", "valkey": "valkey", "redis-official": "redis", "mysql": "mysql", "mariadb": "mariadb", "mongo": "mongo", "mongodb": "mongo"}[strings.ToLower(database)]
			if body["template"] == "" {
				return fmt.Errorf("unknown database %q (postgres, mysql, mariadb, redis, redis-official, mongo)", database)
			}
		case repo != "":
			body["source"] = map[string]any{"type": "repo", "repo": repo, "branch": branch}
			body["deploy"] = true
		case image != "":
			body["source"] = map[string]any{"type": "image", "image": image}
			body["deploy"] = true
		default:
			body["source"] = nil // an empty service; connect a source later
		}
		if len(vars) > 0 {
			m := map[string]string{}
			for _, kv := range vars {
				k, v, ok := strings.Cut(kv, "=")
				if !ok {
					return fmt.Errorf("variable %q must be KEY=VALUE", kv)
				}
				m[k] = v
			}
			body["variables"] = m
		}
		var sv Service
		if err := tg.client.Do(cmd.Context(), http.MethodPost, "/projects/"+tg.project.ID+"/services", body, &sv); err != nil {
			return err
		}
		if asJSON {
			return printJSON(sv)
		}
		fmt.Println("Created service", bold(sv.Name))
		return nil
	}}
	addTargetFlags(c, &t, false)
	c.Flags().StringVarP(&database, "database", "d", "", "Database to add: postgres, mysql, mariadb, redis (Valkey), redis-official, mongo")
	c.Flags().StringVarP(&name, "service", "s", "", "Name of the new service")
	c.Flags().StringVarP(&repo, "repo", "r", "", "Repository to deploy: GitHub owner/name, or the clone URL of any Git server")
	c.Flags().StringVar(&branch, "branch", "", "Branch of the repository")
	c.Flags().StringVarP(&image, "image", "i", "", "Docker image to deploy")
	c.Flags().StringVarP(&stack, "template", "t", "", "Template to add with its databases, wired and deployed: n8n, uptime-kuma, umami… (servera add -t list)")
	c.Flags().StringArrayVarP(&vars, "variables", "v", nil, "KEY=VALUE variable (repeatable)")
	c.Flags().BoolVar(&asJSON, "json", false, "Output in JSON format")
	return c
}

// addStack creates a template's services (an app with its databases) in the project; "list" lists
// the templates.
func addStack(ctx context.Context, tg *target, key string, asJSON bool) error {
	var stacks []struct {
		Key, Name, Description, Category string
		Services                         []struct{ Name string }
	}
	if err := tg.client.Do(ctx, http.MethodGet, "/stacks", nil, &stacks); err != nil {
		return err
	}
	if key == "list" {
		if asJSON {
			return printJSON(stacks)
		}
		for _, st := range stacks {
			fmt.Printf("%-14s %s (%s)\n", st.Key, st.Description, st.Category)
		}
		return nil
	}
	found := false
	keys := []string{}
	for _, st := range stacks {
		keys = append(keys, st.Key)
		found = found || st.Key == strings.ToLower(key)
	}
	if !found {
		return fmt.Errorf("unknown template %q (%s)", key, strings.Join(keys, ", "))
	}
	var created []Service
	if err := tg.client.Do(ctx, http.MethodPost, "/projects/"+tg.project.ID+"/stacks/"+strings.ToLower(key), nil, &created); err != nil {
		return err
	}
	if asJSON {
		return printJSON(created)
	}
	names := []string{}
	for _, sv := range created {
		names = append(names, bold(sv.Name))
	}
	fmt.Printf("Created %s (deploying)\n", strings.Join(names, ", "))
	return nil
}

// ---- deployments ------------------------------------------------------------------------------------

func listDeployments(ctx context.Context, tg *target, limit int) ([]Deployment, error) {
	var deps []Deployment
	err := tg.client.Do(ctx, http.MethodGet, "/services/"+tg.service.Service.ID+"/deployments"+q("environment", tg.env.ID, "limit", strconv.Itoa(limit)), nil, &deps)
	return deps, err
}

func deploymentCmd() *cobra.Command {
	c := &cobra.Command{Use: "deployment", Aliases: []string{"deployments"}, Short: "Manage deployments"}
	var t targetFlags
	var asJSON bool
	var limit int
	list := &cobra.Command{Use: "list", Aliases: []string{"ls"}, Short: "List deployments of a service", RunE: func(cmd *cobra.Command, _ []string) error {
		tg, err := resolve(cmd.Context(), t, true)
		if err != nil {
			return err
		}
		deps, err := listDeployments(cmd.Context(), tg, limit)
		if err != nil {
			return err
		}
		if asJSON {
			return printJSON(deps)
		}
		rows := [][]string{{dim("ID"), dim("STATUS"), dim("TRIGGER"), dim("SOURCE"), dim("CREATED")}}
		for _, d := range deps {
			src := d.Source.Image
			if d.Source.Commit != "" {
				src = d.Source.Commit[:min(7, len(d.Source.Commit))] + " " + truncate(d.Source.Message, 40)
			} else if d.Source.Upload != "" {
				src = "upload " + truncate(d.Source.Message, 40)
			}
			rows = append(rows, []string{d.ID, statusColor(d.Status), d.Trigger, src, ago(d.CreatedAt)})
		}
		table(rows)
		return nil
	}}
	addTargetFlags(list, &t, true)
	list.Flags().BoolVar(&asJSON, "json", false, "Output in JSON format")
	list.Flags().IntVar(&limit, "limit", 20, "Number of deployments")
	up := upCmd()
	up.Aliases = []string{"deploy"}
	c.AddCommand(list, up, redeployCmd())
	return c
}

func redeployCmd() *cobra.Command {
	var t targetFlags
	var yes, asJSON, fromSource bool
	var commit string
	c := &cobra.Command{Use: "redeploy", Short: "Redeploy the latest deployment (or the configured source with --from-source)", RunE: func(cmd *cobra.Command, _ []string) error {
		ctx := cmd.Context()
		tg, err := resolve(ctx, t, true)
		if err != nil {
			return err
		}
		if err := confirm("Redeploy "+tg.service.Service.Name+"?", yes || !isTTY(stdin())); err != nil {
			return err
		}
		var d Deployment
		switch {
		case fromSource:
			err = tg.client.Do(ctx, http.MethodPost, "/services/"+tg.service.Service.ID+"/deployments"+tg.envQ(), nil, &d)
		case commit != "":
			err = tg.client.Do(ctx, http.MethodPost, "/services/"+tg.service.Service.ID+"/deployments"+tg.envQ(), map[string]string{"commit": commit}, &d)
		default:
			deps, lerr := listDeployments(ctx, tg, 1)
			if lerr != nil {
				return lerr
			}
			if len(deps) == 0 {
				return errors.New("the service has no deployment yet: use `servera up` or `servera redeploy --from-source`")
			}
			err = tg.client.Do(ctx, http.MethodPost, "/deployments/"+deps[0].ID+"/redeploy", nil, &d)
		}
		if err != nil {
			return err
		}
		if asJSON {
			return printJSON(d)
		}
		fmt.Printf("Redeploying %s (%s)\n", tg.service.Service.Name, d.ID)
		return nil
	}}
	addTargetFlags(c, &t, true)
	c.Flags().BoolVarP(&yes, "yes", "y", false, "Skip confirmation")
	c.Flags().BoolVar(&asJSON, "json", false, "Output in JSON format")
	c.Flags().BoolVar(&fromSource, "from-source", false, "Deploy the latest commit or image of the configured source")
	c.Flags().StringVar(&commit, "commit", "", "Deploy a specific commit")
	return c
}

func activeDeployment(ctx context.Context, tg *target) (*Deployment, error) {
	if tg.service.Deployment != nil && (tg.service.Deployment.Status == "active" || tg.service.Deployment.Status == "crashed") {
		return tg.service.Deployment, nil
	}
	deps, err := listDeployments(ctx, tg, 20)
	if err != nil {
		return nil, err
	}
	for _, d := range deps {
		if d.Status == "active" || d.Status == "crashed" {
			return &d, nil
		}
	}
	return nil, errors.New("the service has no running deployment")
}

func restartCmd() *cobra.Command {
	var t targetFlags
	var yes, asJSON bool
	c := &cobra.Command{Use: "restart", Short: "Restart the running deployment without rebuilding", RunE: func(cmd *cobra.Command, _ []string) error {
		tg, err := resolve(cmd.Context(), t, true)
		if err != nil {
			return err
		}
		d, err := activeDeployment(cmd.Context(), tg)
		if err != nil {
			return err
		}
		if err := confirm("Restart "+tg.service.Service.Name+"?", yes || !isTTY(stdin())); err != nil {
			return err
		}
		if err := tg.client.Do(cmd.Context(), http.MethodPost, "/deployments/"+d.ID+"/restart", nil, nil); err != nil {
			return err
		}
		if asJSON {
			return printJSON(map[string]string{"restarted": d.ID})
		}
		fmt.Println("Restarted", tg.service.Service.Name)
		return nil
	}}
	addTargetFlags(c, &t, true)
	c.Flags().BoolVarP(&yes, "yes", "y", false, "Skip confirmation")
	c.Flags().BoolVar(&asJSON, "json", false, "Output in JSON format")
	return c
}

func downCmd() *cobra.Command {
	var t targetFlags
	var yes bool
	c := &cobra.Command{Use: "down", Short: "Stop the running deployment of a service", RunE: func(cmd *cobra.Command, _ []string) error {
		tg, err := resolve(cmd.Context(), t, true)
		if err != nil {
			return err
		}
		d, err := activeDeployment(cmd.Context(), tg)
		if err != nil {
			return err
		}
		if err := confirm("Stop "+tg.service.Service.Name+"? It goes offline until the next deploy.", yes); err != nil {
			return err
		}
		if err := tg.client.Do(cmd.Context(), http.MethodPost, "/deployments/"+d.ID+"/cancel", nil, nil); err != nil {
			return err
		}
		fmt.Println("Stopped", tg.service.Service.Name)
		return nil
	}}
	addTargetFlags(c, &t, true)
	c.Flags().BoolVarP(&yes, "yes", "y", false, "Skip confirmation")
	return c
}

func scaleCmd() *cobra.Command {
	var t targetFlags
	var asJSON bool
	c := &cobra.Command{Use: "scale REPLICAS | REGION=REPLICAS...", Short: "Set the number of replicas", Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			total := 0
			for _, a := range args {
				_, n, ok := strings.Cut(a, "=")
				if !ok {
					n = a
				}
				v, err := strconv.Atoi(n)
				if err != nil || v < 0 {
					return fmt.Errorf("invalid replica count %q", a)
				}
				total += v
			}
			if total < 1 || total > 50 {
				return errors.New("replicas must be between 1 and 50")
			}
			tg, err := resolve(cmd.Context(), t, true)
			if err != nil {
				return err
			}
			var cfg map[string]any
			path := "/services/" + tg.service.Service.ID + "/config" + tg.envQ()
			if err := tg.client.Do(cmd.Context(), http.MethodGet, path, nil, &cfg); err != nil {
				return err
			}
			dep, _ := cfg["deploy"].(map[string]any)
			if dep == nil {
				dep = map[string]any{}
			}
			dep["replicas"] = total
			cfg["deploy"] = dep
			if err := tg.client.Do(cmd.Context(), http.MethodPut, path, cfg, nil); err != nil {
				return err
			}
			var d Deployment
			if err := tg.client.Do(cmd.Context(), http.MethodPost, "/services/"+tg.service.Service.ID+"/deployments"+tg.envQ(), nil, &d); err != nil {
				return err
			}
			if asJSON {
				return printJSON(map[string]any{"replicas": total, "deployment": d})
			}
			fmt.Printf("Scaling %s to %d replica(s)\n", tg.service.Service.Name, total)
			return nil
		}}
	addTargetFlags(c, &t, true)
	c.Flags().BoolVar(&asJSON, "json", false, "Output in JSON format")
	return c
}

// ---- domains and volumes -----------------------------------------------------------------------------

func domainCmd() *cobra.Command {
	var t targetFlags
	var port int
	var asJSON, yes bool
	c := &cobra.Command{Use: "domain [DOMAIN]", Short: "Generate a domain, or add a custom one", Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			tg, err := resolve(cmd.Context(), t, true)
			if err != nil {
				return err
			}
			body := map[string]any{}
			if len(args) == 1 {
				body["hostname"] = args[0]
			}
			if port > 0 {
				body["targetPort"] = port
			}
			var d map[string]any
			if err := tg.client.Do(cmd.Context(), http.MethodPost, "/services/"+tg.service.Service.ID+"/domains"+tg.envQ(), body, &d); err != nil {
				return err
			}
			var dns *DomainDNS
			if len(args) == 1 && d["kind"] == "custom" {
				r := setUpDomainDNS(cmd.Context(), tg.client, fmt.Sprint(d["id"]), false)
				dns = &r
				d["dns"] = r
			}
			if asJSON {
				return printJSON(d)
			}
			fmt.Println(bold(fmt.Sprint(d["hostname"])))
			if dns != nil {
				switch dns.Status {
				case "set-up", "already":
					fmt.Println(dim("DNS: " + dns.Detail))
				case "needs-confirmation":
					fmt.Println(dim("DNS: " + dns.Detail))
				default:
					fmt.Println(dim("Point an A/AAAA record (or a CNAME) for this name at your Servera server. The certificate is issued on the first HTTPS request."))
					fmt.Println(dim("(Cloudflare: " + dns.Detail + ")"))
				}
			}
			return nil
		}}
	domainTargetFlags(c, &t)
	c.Flags().IntVarP(&port, "port", "p", 0, "Port the domain routes to")
	c.Flags().BoolVar(&asJSON, "json", false, "Output in JSON format")
	list := &cobra.Command{Use: "list", Aliases: []string{"ls"}, Short: "List the service's domains", RunE: func(cmd *cobra.Command, _ []string) error {
		tg, err := resolve(cmd.Context(), t, true)
		if err != nil {
			return err
		}
		var ds []map[string]any
		if err := tg.client.Do(cmd.Context(), http.MethodGet, "/services/"+tg.service.Service.ID+"/domains"+tg.envQ(), nil, &ds); err != nil {
			return err
		}
		if asJSON {
			return printJSON(ds)
		}
		for _, d := range ds {
			fmt.Printf("%s  %s\n", d["hostname"], dim(fmt.Sprint(d["kind"])))
		}
		return nil
	}}
	del := &cobra.Command{Use: "delete DOMAIN", Aliases: []string{"remove", "rm"}, Short: "Delete a domain", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			tg, err := resolve(cmd.Context(), t, true)
			if err != nil {
				return err
			}
			var ds []map[string]any
			if err := tg.client.Do(cmd.Context(), http.MethodGet, "/services/"+tg.service.Service.ID+"/domains"+tg.envQ(), nil, &ds); err != nil {
				return err
			}
			for _, d := range ds {
				if strings.EqualFold(fmt.Sprint(d["hostname"]), args[0]) {
					if err := confirm("Delete domain "+args[0]+"?", yes); err != nil {
						return err
					}
					return tg.client.Do(cmd.Context(), http.MethodDelete, "/domains/"+fmt.Sprint(d["id"]), nil, nil)
				}
			}
			return fmt.Errorf("domain %s not found on %s", args[0], tg.service.Service.Name)
		}}
	for _, sc := range []*cobra.Command{list, del} {
		domainTargetFlags(sc, &t)
		sc.Flags().BoolVar(&asJSON, "json", false, "Output in JSON format")
	}
	del.Flags().BoolVarP(&yes, "yes", "y", false, "Skip confirmation")
	var replace bool
	dns := &cobra.Command{Use: "dns DOMAIN", Short: "Point a custom domain at the service through Cloudflare", Args: cobra.ExactArgs(1),
		Long: "Creates the domain's DNS records in Cloudflare, with the token the installation has. Records that exist\n" +
			"there now are only replaced with --replace: that moves the traffic they carry to this service.",
		RunE: func(cmd *cobra.Command, args []string) error {
			tg, err := resolve(cmd.Context(), t, true)
			if err != nil {
				return err
			}
			id, err := findDomainID(cmd.Context(), tg, args[0])
			if err != nil {
				return err
			}
			r := setUpDomainDNS(cmd.Context(), tg.client, id, replace)
			if asJSON {
				return printJSON(r)
			}
			for _, ch := range r.Changes {
				if ch.Action == "keep" {
					continue
				}
				line := "  " + ch.Action
				if ch.Before != nil {
					line += " " + ch.Before.Type + " " + ch.Before.Content
				}
				if ch.After != nil {
					line += " → " + ch.After.Type + " " + ch.After.Content
				}
				fmt.Println(dim(line))
			}
			fmt.Println(r.Detail)
			if r.Status == "manual" || r.Status == "needs-confirmation" {
				return &exitError{code: 1}
			}
			return nil
		}}
	domainTargetFlags(dns, &t)
	dns.Flags().BoolVar(&replace, "replace", false, "Replace the records the name has in Cloudflare now")
	dns.Flags().BoolVar(&asJSON, "json", false, "Output in JSON format")
	c.AddCommand(list, del, domainStatusCmd(), dns)
	return c
}

// domainTargetFlags: in `domain`, -p is the port (as in Railway), so --project has no shorthand.
func domainTargetFlags(c *cobra.Command, t *targetFlags) {
	c.Flags().StringVar(&t.project, "project", "", "Project ID or name (defaults to linked project)")
	c.Flags().StringVarP(&t.environment, "environment", "e", "", "Environment ID or name (defaults to linked environment)")
	c.Flags().StringVarP(&t.service, "service", "s", "", "Service ID or name (defaults to linked service)")
}

func volumeCmd() *cobra.Command {
	var t targetFlags
	var asJSON, yes bool
	var mount, volume string
	c := &cobra.Command{Use: "volume", Aliases: []string{"volumes"}, Short: "Manage volumes"}
	list := &cobra.Command{Use: "list", Aliases: []string{"ls"}, Short: "List the service's volumes", RunE: func(cmd *cobra.Command, _ []string) error {
		tg, err := resolve(cmd.Context(), t, true)
		if err != nil {
			return err
		}
		var vs []map[string]any
		if err := tg.client.Do(cmd.Context(), http.MethodGet, "/services/"+tg.service.Service.ID+"/volumes"+tg.envQ(), nil, &vs); err != nil {
			return err
		}
		if asJSON {
			return printJSON(vs)
		}
		for _, v := range vs {
			fmt.Printf("%s  %s  %s\n", v["name"], v["mountPath"], dim(fmt.Sprint(v["id"])))
		}
		return nil
	}}
	add := &cobra.Command{Use: "add", Aliases: []string{"create", "new"}, Short: "Add a volume to the service", RunE: func(cmd *cobra.Command, _ []string) error {
		tg, err := resolve(cmd.Context(), t, true)
		if err != nil {
			return err
		}
		var v map[string]any
		if err := tg.client.Do(cmd.Context(), http.MethodPost, "/services/"+tg.service.Service.ID+"/volumes"+tg.envQ(), map[string]string{"mountPath": mount}, &v); err != nil {
			return err
		}
		if asJSON {
			return printJSON(v)
		}
		fmt.Printf("Added volume at %s; it is mounted on the next deploy\n", mount)
		return nil
	}}
	add.Flags().StringVarP(&mount, "mount-path", "m", "", "Mount path inside the container")
	_ = add.MarkFlagRequired("mount-path")
	del := &cobra.Command{Use: "delete", Aliases: []string{"remove", "rm"}, Short: "Delete a volume (the service must be stopped)", RunE: func(cmd *cobra.Command, _ []string) error {
		tg, err := resolve(cmd.Context(), t, true)
		if err != nil {
			return err
		}
		var vs []map[string]any
		if err := tg.client.Do(cmd.Context(), http.MethodGet, "/services/"+tg.service.Service.ID+"/volumes"+tg.envQ(), nil, &vs); err != nil {
			return err
		}
		for _, v := range vs {
			if volume == "" || v["id"] == volume || v["name"] == volume || v["mountPath"] == volume {
				if err := confirm(fmt.Sprintf("Delete volume %s (%s)?", v["name"], v["mountPath"]), yes); err != nil {
					return err
				}
				return tg.client.Do(cmd.Context(), http.MethodDelete, "/services/"+tg.service.Service.ID+"/volumes/"+fmt.Sprint(v["id"])+tg.envQ(), nil, nil)
			}
		}
		return errors.New("volume not found")
	}}
	del.Flags().StringVarP(&volume, "volume", "v", "", "Volume ID, name or mount path")
	del.Flags().BoolVarP(&yes, "yes", "y", false, "Skip confirmation")
	for _, sc := range []*cobra.Command{list, add, del} {
		addTargetFlags(sc, &t, true)
		sc.Flags().BoolVar(&asJSON, "json", false, "Output in JSON format")
	}
	c.AddCommand(list, add, del)
	var ft targetFlags
	c.AddCommand(volumeFilesCmds(&ft)...)
	return c
}

// ---- cron, metrics, templates ------------------------------------------------------------------------

func cronCmd() *cobra.Command {
	var t targetFlags
	c := &cobra.Command{Use: "cron", Short: "Run a cron service off-schedule"}
	run := &cobra.Command{Use: "run", Short: "Trigger a cron service now", RunE: func(cmd *cobra.Command, _ []string) error {
		tg, err := resolve(cmd.Context(), t, true)
		if err != nil {
			return err
		}
		if err := tg.client.Do(cmd.Context(), http.MethodPost, "/services/"+tg.service.Service.ID+"/cron/run"+tg.envQ(), nil, nil); err != nil {
			return err
		}
		fmt.Println("Started", tg.service.Service.Name, "- follow it with `servera logs -d`")
		return nil
	}}
	addTargetFlags(run, &t, true)
	c.AddCommand(run, cronListCmd())
	return c
}

func metricsCmd() *cobra.Command {
	var t targetFlags
	var all, asJSON bool
	c := &cobra.Command{Use: "metrics", Short: "Show current CPU and memory usage", RunE: func(cmd *cobra.Command, _ []string) error {
		tg, err := resolve(cmd.Context(), t, !all)
		if err != nil {
			return err
		}
		svcs, err := tg.client.Canvas(cmd.Context(), tg.project.ID, tg.env.ID)
		if err != nil {
			return err
		}
		type m struct {
			Service  string  `json:"service"`
			CPU      float64 `json:"cpuPercent"`
			MemoryMB float64 `json:"memoryMB"`
		}
		var out []m
		for _, s := range svcs {
			if all || s.Service.ID == tg.service.Service.ID {
				out = append(out, m{s.Service.Name, s.CPU, s.MemoryMB})
			}
		}
		if asJSON {
			return printJSON(out)
		}
		rows := [][]string{{dim("SERVICE"), dim("CPU"), dim("MEMORY")}}
		for _, x := range out {
			rows = append(rows, []string{x.Service, fmt.Sprintf("%.1f%%", x.CPU), fmt.Sprintf("%.0f MB", x.MemoryMB)})
		}
		table(rows)
		return nil
	}}
	addTargetFlags(c, &t, true)
	c.Flags().BoolVarP(&all, "all", "a", false, "All services of the environment")
	c.Flags().BoolVar(&asJSON, "json", false, "Output in JSON format")
	return c
}

type template struct {
	Key, Name, Description, Image, License string
}

func templatesCmd() *cobra.Command {
	var asJSON bool
	c := &cobra.Command{Use: "templates", Aliases: []string{"template"}, Short: "List one-click templates", RunE: func(cmd *cobra.Command, _ []string) error {
		cfg, err := LoadConfig()
		if err != nil {
			return err
		}
		cl, err := NewClient(cfg)
		if err != nil {
			return err
		}
		var ts []template
		if err := cl.Do(cmd.Context(), http.MethodGet, "/templates", nil, &ts); err != nil {
			return err
		}
		if asJSON {
			return printJSON(ts)
		}
		rows := [][]string{{dim("TEMPLATE"), dim("NAME"), dim("IMAGE"), dim("LICENSE")}}
		for _, x := range ts {
			rows = append(rows, []string{x.Key, x.Name, x.Image, x.License})
		}
		table(rows)
		return nil
	}}
	c.Flags().BoolVar(&asJSON, "json", false, "Output in JSON format")
	c.AddCommand(templatesSearchCmd())
	return c
}

func deployTemplateCmd() *cobra.Command {
	var t targetFlags
	var tmpl []string
	c := &cobra.Command{Use: "deploy", Short: "Provision a template (database) into the project", RunE: func(cmd *cobra.Command, _ []string) error {
		tg, err := resolve(cmd.Context(), t, false)
		if err != nil {
			return err
		}
		if len(tmpl) == 0 {
			return errors.New("pass --template (see `servera templates`)")
		}
		for _, k := range tmpl {
			var sv Service
			if err := tg.client.Do(cmd.Context(), http.MethodPost, "/projects/"+tg.project.ID+"/services", map[string]any{"template": k}, &sv); err != nil {
				return err
			}
			fmt.Println("Deployed", bold(sv.Name))
		}
		return nil
	}}
	addTargetFlags(c, &t, false)
	c.Flags().StringArrayVarP(&tmpl, "template", "t", nil, "Template key (repeatable)")
	return c
}

// ---- helpers -------------------------------------------------------------------------------------------

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n-1] + "…"
}

func ago(ts string) string {
	t, err := time.Parse(time.RFC3339Nano, ts)
	if err != nil {
		return ts
	}
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	}
	return fmt.Sprintf("%dd ago", int(d.Hours()/24))
}
