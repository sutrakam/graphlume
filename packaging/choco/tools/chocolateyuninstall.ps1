$ErrorActionPreference = 'Stop'
# The zip is unpacked into the package's tools folder; Chocolatey removes the
# folder and its shim. Hooks and ~/.graphlume are the user's: `graphlume hooks
# remove --all` removes the hooks before uninstalling.
