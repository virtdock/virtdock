import type { HandleClientError } from '@sveltejs/kit/hooks';

// Keep the technical detail of unexpected errors so the error page can show
// it to admins. Everyone else still only sees the generic message.
export const handleError: HandleClientError = ({ error, kind }) => {
	if (kind !== 'unknown') return;
	console.error(error);
	const detail = error instanceof Error ? (error.stack ?? `${error.name}: ${error.message}`) : String(error);
	return { detail };
};
