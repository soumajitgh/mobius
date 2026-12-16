# Prompt for shells in a Mobius session sandbox. The sandbox runs as the
# workspace owner's user ID, which has no name in /etc/passwd, so Ubuntu's
# default prompt shows "I have no name!". This one shows the path inside the
# workspace instead. A repository's own ~/.bashrc can still replace it.
if [ -n "${BASH_VERSION-}" ] && [ -n "${PS1-}" ]; then
	PS1='\[\e[1;32m\]mobius\[\e[0m\] \[\e[1;34m\]${PWD/#\/workspace/workspace}\[\e[0m\] \$ '
fi
