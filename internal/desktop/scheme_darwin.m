#import <AppKit/AppKit.h>

// clackSchemeOwner is the bundle path of the app that opens url ("" for
// none); the caller frees it.
char *clackSchemeOwner(const char *url) {
	@autoreleasepool {
		NSURL *app = [NSWorkspace.sharedWorkspace URLForApplicationToOpenURL:[NSURL URLWithString:@(url)]];
		return strdup(app.path.UTF8String ?: "");
	}
}

char *clackOwnBundle(void) {
	@autoreleasepool {
		return strdup(NSBundle.mainBundle.bundlePath.UTF8String ?: "");
	}
}

// clackSetSchemeOwner makes the app at path open scheme, and waits for the
// answer for a few seconds. 0 is done.
int clackSetSchemeOwner(const char *path, const char *scheme) {
	@autoreleasepool {
		if (@available(macOS 12.0, *)) {
			dispatch_semaphore_t done = dispatch_semaphore_create(0);
			__block int res = 1;
			[NSWorkspace.sharedWorkspace setDefaultApplicationAtURL:[NSURL fileURLWithPath:@(path)]
									   toOpenURLsWithScheme:@(scheme)
									      completionHandler:^(NSError *err) {
				res = err ? 1 : 0;
				dispatch_semaphore_signal(done);
			}];
			if (dispatch_semaphore_wait(done, dispatch_time(DISPATCH_TIME_NOW, 5 * NSEC_PER_SEC)) != 0) return 2;
			return res;
		}
		return 3;
	}
}
