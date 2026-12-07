declare module '@novnc/novnc' {
	export default class RFB extends EventTarget {
		constructor(target: HTMLElement, url: string, options?: { wsProtocols?: string[]; credentials?: { password?: string; username?: string } });
		scaleViewport: boolean;
		resizeSession: boolean;
		viewOnly: boolean;
		focusOnClick: boolean;
		background: string;
		qualityLevel: number;
		compressionLevel: number;
		disconnect(): void;
		sendCredentials(c: { password?: string; username?: string }): void;
		sendKey(keysym: number, code: string | null, down?: boolean): void;
		sendCtrlAltDel(): void;
		focus(): void;
		blur(): void;
		clipboardPasteFrom(text: string): void;
	}
}
