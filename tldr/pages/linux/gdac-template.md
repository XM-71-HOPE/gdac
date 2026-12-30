# gdac template

> Manage reusable job definitions on this client.
> Pass a template name without a prefix here. Use `@name` with `gdac new`, `gdac check` and `gdac submit`.

- List templates and their resource requirements:

`gdac template list`

- Create a template in the editor:

`gdac template new {{baseline}}`

- Save the definition of an existing job:

`gdac template save {{job_id}} {{baseline}}`

- Inspect the saved TOML:

`gdac template show {{baseline}}`

- Make a copy before trying a change:

`gdac template copy {{baseline}} {{trial}}`

- Edit the copy:

`gdac template edit {{trial}}`

- Check a new run with an independent job name:

`gdac check @{{trial}} --name {{trial-17}}`
