package parse

import (
	"testing"
)


// afSessionExcerpt is cut from AFNetworking's AFURLSessionManager.m (MIT
// licence): a conditional group inside an @interface and one that splits an
// `if` in a method, and an availability macro the grammar does not know at
// the end of a property, a method and a typedef. The whole file came back with
// no class, 80 of its 84 methods, and definitions named `if` and
// `NSStringFromSelector` taken from `if ([x isEqualToString:NSStringFromSelector(...)])`.
const afSessionExcerpt = `@interface AFURLSessionManagerTaskDelegate : NSObject <NSURLSessionTaskDelegate, NSURLSessionDataDelegate, NSURLSessionDownloadDelegate>
- (instancetype)initWithTask:(NSURLSessionTask *)task;
#if AF_CAN_INCLUDE_SESSION_TASK_METRICS
@property (nonatomic, strong) NSURLSessionTaskMetrics *sessionTaskMetrics AF_API_AVAILABLE(ios(10), macosx(10.12), watchos(3), tvos(10));
#endif
@property (nonatomic, copy) AFURLSessionTaskCompletionHandler completionHandler;
@end

@implementation AFURLSessionManagerTaskDelegate

- (instancetype)initWithTask:(NSURLSessionTask *)task {
    for (NSProgress *progress in @[ _uploadProgress, _downloadProgress ])
    {
#if AF_CAN_USE_AT_AVAILABLE
        if (@available(macOS 10.11, *))
#else
        if ([progress respondsToSelector:@selector(setResumingHandler:)])
#endif
        {
            progress.resumingHandler = ^{
                [weakTask resume];
            };
        }
    }
    return self;
}

- (NSArray *)tasksForKeyPath:(NSString *)keyPath {
    __block NSArray *tasks = nil;
    dispatch_semaphore_t semaphore = dispatch_semaphore_create(0);
    [self.session getTasksWithCompletionHandler:^(NSArray *dataTasks, NSArray *uploadTasks, NSArray *downloadTasks) {
        if ([keyPath isEqualToString:NSStringFromSelector(@selector(dataTasks))]) {
            tasks = dataTasks;
        } else if ([keyPath isEqualToString:NSStringFromSelector(@selector(uploadTasks))]) {
            tasks = uploadTasks;
        } else if ([keyPath isEqualToString:NSStringFromSelector(@selector(downloadTasks))]) {
            tasks = downloadTasks;
        } else if ([keyPath isEqualToString:NSStringFromSelector(@selector(tasks))]) {
            tasks = [@[dataTasks, uploadTasks, downloadTasks] valueForKeyPath:@"@unionOfArrays.self"];
        }

        dispatch_semaphore_signal(semaphore);
    }];

    dispatch_semaphore_wait(semaphore, DISPATCH_TIME_FOREVER);

    return tasks;
}

- (void)URLSession:(NSURLSession *)session
              task:(NSURLSessionTask *)task
didFinishCollectingMetrics:(NSURLSessionTaskMetrics *)metrics AF_API_AVAILABLE(ios(10), macosx(10.12), watchos(3), tvos(10))
{
    [self.delegate URLSession:session task:task didFinishCollectingMetrics:metrics];
}

@end
`

func TestObjCRecoversDefinitionsAroundConditionalsAndAvailabilityMacros(t *testing.T) {
	res := parseAs(t, "objc", "AFURLSessionManager.m", afSessionExcerpt)
	if res.ErrorNodes != 0 {
		t.Errorf("%d error nodes after the masks, want 0", res.ErrorNodes)
	}
	wantList(t, "definitions", defList(res), []string{
		"1 class AFURLSessionManagerTaskDelegate",
		"2 method initWithTask:",
		"4 field sessionTaskMetrics",
		"6 field completionHandler",
		"9 class AFURLSessionManagerTaskDelegate",
		"11 method initWithTask:",
		"28 method tasksForKeyPath:",
		"50 method URLSession:task:didFinishCollectingMetrics:",
	})
}
