#import <Security/Security.h>
#import <UIKit/UIKit.h>
#import <LocalAuthentication/LocalAuthentication.h>
#import <UserNotifications/UserNotifications.h>
#ifndef FIXTURE_MODE
#define FIXTURE_MODE @"healthy"
#endif
// After sign-in: a field whose Return key does not close the keyboard, a
// button the keyboard covers at the bottom of the screen, and a notification
// permission request.
@interface Home : UIViewController <UITextFieldDelegate>
@property(nonatomic, strong) UILabel *status;
@end
@implementation Home
- (void)viewDidLoad {
  [super viewDidLoad]; self.view.backgroundColor = UIColor.systemBackgroundColor;
  UILabel *title = [[UILabel alloc] initWithFrame:CGRectMake(30,80,300,40)];
  title.accessibilityIdentifier = @"home.title"; title.text = @"Welcome"; [self.view addSubview:title];
  UITextField *note = [[UITextField alloc] initWithFrame:CGRectMake(30,140,300,50)];
  note.borderStyle = UITextBorderStyleRoundedRect; note.placeholder = @"Note";
  note.accessibilityIdentifier = @"note"; note.delegate = self; [self.view addSubview:note];
  UIButton *notify = [UIButton buttonWithType:UIButtonTypeSystem];
  notify.frame = CGRectMake(30,210,300,50); notify.accessibilityIdentifier = @"notify";
  [notify setTitle:@"Turn on notifications" forState:UIControlStateNormal];
  [notify addTarget:self action:@selector(notify:) forControlEvents:UIControlEventTouchUpInside];
  [self.view addSubview:notify];
#ifndef SYSTEM_SAVE_SHEET
  for (NSString *name in @[@"offer", @"unrelated"]) {
    UIButton *sheet = [UIButton buttonWithType:UIButtonTypeSystem];
    sheet.frame = CGRectMake(30, [name isEqual:@"offer"] ? 330 : 390, 300, 50);
    sheet.accessibilityIdentifier = name;
    [sheet setTitle:name forState:UIControlStateNormal];
    [sheet addTarget:self action:@selector(showSheet:) forControlEvents:UIControlEventTouchUpInside];
    [self.view addSubview:sheet];
  }
#endif
  CGFloat bottom = UIScreen.mainScreen.bounds.size.height;
  UIButton *next = [UIButton buttonWithType:UIButtonTypeSystem];
  next.frame = CGRectMake(30,bottom-140,300,50); next.accessibilityIdentifier = @"continue";
  [next setTitle:@"Continue" forState:UIControlStateNormal];
  [next addTarget:self action:@selector(next:) forControlEvents:UIControlEventTouchUpInside];
  [self.view addSubview:next];
  self.status = [[UILabel alloc] initWithFrame:CGRectMake(30,280,300,50)];
  self.status.accessibilityIdentifier = @"home.status"; self.status.text = @"Ready"; [self.view addSubview:self.status];
}
// Return keeps the keyboard up, as many real forms do.
- (BOOL)textFieldShouldReturn:(UITextField *)field { self.status.text = [@"Noted " stringByAppendingString:field.text]; return NO; }
- (void)next:(id)sender { self.status.text = @"Continued"; }
#ifndef SYSTEM_SAVE_SHEET
// Same buttons, different titles. Only the password sheet may be declined.
// Compiled out where only a sheet presented by iOS may be answered.
- (void)showSheet:(UIButton *)sender {
  BOOL offer = [sender.accessibilityIdentifier isEqual:@"offer"];
  NSString *title = offer ? @"Save Password?" : @"Save changes?";
  UIAlertController *sheet = [UIAlertController alertControllerWithTitle:title message:nil preferredStyle:UIAlertControllerStyleActionSheet];
  [sheet addAction:[UIAlertAction actionWithTitle:@"Save Password" style:UIAlertActionStyleDefault handler:^(UIAlertAction *action) {
    self.status.text = @"Saved";
  }]];
  [sheet addAction:[UIAlertAction actionWithTitle:@"Not Now" style:UIAlertActionStyleCancel handler:^(UIAlertAction *action) {
    self.status.text = offer ? @"Declined" : @"Closed";
  }]];
  [self presentViewController:sheet animated:YES completion:nil];
}
#endif
- (void)notify:(id)sender {
  [UNUserNotificationCenter.currentNotificationCenter requestAuthorizationWithOptions:UNAuthorizationOptionAlert completionHandler:^(BOOL granted, NSError *error) {
    dispatch_async(dispatch_get_main_queue(), ^{ self.status.text = granted ? @"Notifications on" : @"Notifications off"; });
  }];
}
@end
// Reports its text to accessibility late, as a framework that draws and
// describes its own controls can. Until then it still shows its hint.
@interface LateField : UITextField
@property(nonatomic, copy) NSString *reported;
@end
@implementation LateField
- (instancetype)initWithFrame:(CGRect)frame {
  if ((self = [super initWithFrame:frame])) [self addTarget:self action:@selector(edited) forControlEvents:UIControlEventEditingChanged];
  return self;
}
- (void)edited {
  NSString *text = self.text;
  dispatch_after(dispatch_time(DISPATCH_TIME_NOW, 600 * NSEC_PER_MSEC), dispatch_get_main_queue(), ^{ self.reported = text; });
}
- (NSString *)accessibilityValue { return self.reported.length ? self.reported : self.placeholder; }
@end
@interface Finance : UIViewController <UITextFieldDelegate>
@property(nonatomic, strong) UITextField *amount;
@property(nonatomic, strong) UILabel *receipt;
@property(nonatomic, strong) UILabel *auth;
@property(nonatomic, strong) UITextField *username;
@property(nonatomic, strong) UITextField *password;
@end
@implementation Finance
// Synthetic presence marker. Check existence only, never read any item data.
- (NSDictionary *)marker {
  return @{(__bridge id)kSecClass: (__bridge id)kSecClassGenericPassword,
           (__bridge id)kSecAttrService: @"9l.fixture.marker"};
}
- (void)viewDidLoad {
  [super viewDidLoad]; self.view.backgroundColor = UIColor.systemBackgroundColor;
  if ([FIXTURE_MODE isEqual:@"isolation"]) {
    self.receipt = [[UILabel alloc] initWithFrame:CGRectMake(30,120,300,50)];
    self.receipt.accessibilityIdentifier = @"session.status";
    BOOL clean = ![NSUserDefaults.standardUserDefaults boolForKey:@"visited"] &&
      SecItemCopyMatching((__bridge CFDictionaryRef)[self marker], NULL) == errSecItemNotFound;
    self.receipt.text = clean ? @"Signed out" : @"Residual";
    [self.view addSubview:self.receipt];
    UIButton *button = [UIButton buttonWithType:UIButtonTypeSystem];
    button.frame = CGRectMake(30,200,200,50);
    [button setTitle:@"Sign in" forState:UIControlStateNormal];
    button.accessibilityIdentifier = @"sign-in";
    [button addTarget:self action:@selector(markVisit:) forControlEvents:UIControlEventTouchUpInside];
    [self.view addSubview:button];
    return;
  }
  Class field = [FIXTURE_MODE isEqual:@"healthy"] ? LateField.class : UITextField.class;
  self.amount = [[field alloc] initWithFrame:CGRectMake(30,100,300,50)];
  self.amount.borderStyle = UITextBorderStyleRoundedRect;
  self.amount.placeholder = @"Amount"; self.amount.accessibilityIdentifier = @"amount";
  [self.view addSubview:self.amount];
  for (int i=0; i<([FIXTURE_MODE isEqual:@"ambiguous"]?2:1); i++) {
    UIButton *send = [UIButton buttonWithType:UIButtonTypeSystem];
    send.frame = CGRectMake(30+i*160,180,140,50);
    [send setTitle:@"Send" forState:UIControlStateNormal];
    if (![FIXTURE_MODE isEqual:@"missing"] && ![FIXTURE_MODE isEqual:@"label-only"]) send.accessibilityIdentifier = @"send";
    if ([FIXTURE_MODE isEqual:@"label-only"]) send.accessibilityLabel = @"send";
    [send addTarget:self action:@selector(send:) forControlEvents:UIControlEventTouchUpInside];
    [self.view addSubview:send];
  }
  self.receipt = [[UILabel alloc] initWithFrame:CGRectMake(30,260,300,50)];
  self.receipt.accessibilityIdentifier = @"receipt"; self.receipt.text = @"Pending";
  [self.view addSubview:self.receipt];
  if ([FIXTURE_MODE isEqual:@"healthy"]) {
    UITextView *message = [[UITextView alloc] initWithFrame:CGRectMake(30,320,300,70)];
    message.accessibilityIdentifier = @"message"; message.accessibilityLabel = @"Message";
    message.text = @"Hello";
    [self.view addSubview:message];
    UITextField *prefilled = [[UITextField alloc] initWithFrame:CGRectMake(30,400,300,50)];
    prefilled.accessibilityIdentifier = @"prefilled";
    prefilled.placeholder = @"Amount"; prefilled.text = @"Amount";
    [self.view addSubview:prefilled];
  }
  if ([@[@"login", @"save-password"] containsObject:FIXTURE_MODE]) {
    // A password login with AutoFill content types, which is what makes iOS
    // offer to save the password once the login screen goes away.
    self.username = [[UITextField alloc] initWithFrame:CGRectMake(30,340,300,44)];
    self.username.borderStyle = UITextBorderStyleRoundedRect; self.username.placeholder = @"Email";
    self.username.textContentType = UITextContentTypeUsername; self.username.keyboardType = UIKeyboardTypeEmailAddress;
    self.username.autocapitalizationType = UITextAutocapitalizationTypeNone; self.username.accessibilityIdentifier = @"username";
    [self.view addSubview:self.username];
    self.password = [[UITextField alloc] initWithFrame:CGRectMake(30,394,300,44)];
    self.password.borderStyle = UITextBorderStyleRoundedRect; self.password.placeholder = @"Password";
    self.password.textContentType = UITextContentTypePassword; self.password.secureTextEntry = YES;
    self.password.returnKeyType = UIReturnKeyGo; self.password.delegate = self; self.password.accessibilityIdentifier = @"password";
    [self.view addSubview:self.password];
    UIButton *login = [UIButton buttonWithType:UIButtonTypeSystem];
    login.frame = CGRectMake(30,450,300,50); login.accessibilityIdentifier = @"log-in";
    [login setTitle:@"Log in" forState:UIControlStateNormal];
    [login addTarget:self action:@selector(logIn:) forControlEvents:UIControlEventTouchUpInside];
    [self.view addSubview:login];
  }
  if ([FIXTURE_MODE isEqual:@"biometric"]) {
    // A sign-in behind the system Face ID / Touch ID prompt. The status says
    // when the request starts, so a test can wait for it before presenting.
    UIButton *signIn = [UIButton buttonWithType:UIButtonTypeSystem];
    signIn.frame = CGRectMake(30,340,300,50); signIn.accessibilityIdentifier = @"sign-in";
    [signIn setTitle:@"Sign in with biometrics" forState:UIControlStateNormal];
    [signIn addTarget:self action:@selector(signIn:) forControlEvents:UIControlEventTouchUpInside];
    [self.view addSubview:signIn];
    self.auth = [[UILabel alloc] initWithFrame:CGRectMake(30,420,300,50)];
    self.auth.accessibilityIdentifier = @"auth.status"; self.auth.text = @"Locked";
    [self.view addSubview:self.auth];
  }
}
// Return in the password field logs in, as a real login form does.
- (BOOL)textFieldShouldReturn:(UITextField *)field { if (field == self.password) [self logIn:field]; return NO; }
- (void)logIn:(id)sender {
  if (self.username.text.length == 0 || self.password.text.length == 0) return;
  [self.view endEditing:YES];
  // The login screen leaves the window, as after a real sign-in; that is
  // when iOS offers to save the password.
  self.view.window.rootViewController = [Home new];
}
- (void)signIn:(id)sender {
  LAContext *context = [LAContext new]; NSError *error = nil;
  if (![context canEvaluatePolicy:LAPolicyDeviceOwnerAuthenticationWithBiometrics error:&error]) { self.auth.text = @"Unavailable"; return; }
  self.auth.text = @"Prompting";
  [context evaluatePolicy:LAPolicyDeviceOwnerAuthenticationWithBiometrics localizedReason:@"Sign in" reply:^(BOOL success, NSError *failure) {
    dispatch_async(dispatch_get_main_queue(), ^{ self.auth.text = success ? @"Authenticated" : @"Not recognized"; });
  }];
}
- (void)markVisit:(id)sender {
  [NSUserDefaults.standardUserDefaults setBool:YES forKey:@"visited"];
  BOOL saved = SecItemAdd((__bridge CFDictionaryRef)[self marker], NULL) == errSecSuccess &&
    SecItemCopyMatching((__bridge CFDictionaryRef)[self marker], NULL) == errSecSuccess;
  self.receipt.text = saved ? @"Signed in" : @"Write failed";
}
- (void)send:(id)sender {
  NSString *documents = NSSearchPathForDirectoriesInDomains(NSDocumentDirectory,NSUserDomainMask,YES).firstObject;
  [@"started" writeToFile:[documents stringByAppendingPathComponent:@"started"] atomically:YES encoding:NSUTF8StringEncoding error:nil];
  self.receipt.text = [FIXTURE_MODE isEqual:@"defect"] ? @"Sent $999" : [@"Sent $" stringByAppendingString:self.amount.text];
  [self.view endEditing:YES];
}
@end
// Restart fixture. The session is a file, so it outlives the process. A test
// may leave a plan for later launches, from the host: exit before
// UIKit starts, exit once in front, block or postpone the first window.
static NSString *RestartFile(NSString *name) {
  return [NSSearchPathForDirectoriesInDomains(NSDocumentDirectory,NSUserDomainMask,YES).firstObject stringByAppendingPathComponent:name];
}
static NSString *RestartPlan = @"";
static void TakeRestartPlan(void) {
  NSString *file = RestartFile(@"next-launch");
  RestartPlan = [NSString stringWithContentsOfFile:file encoding:NSUTF8StringEncoding error:nil] ?: @"";
}
@interface Restart : UIViewController
@end
@implementation Restart
- (void)viewDidLoad { [super viewDidLoad]; self.view.backgroundColor = UIColor.systemBackgroundColor; [self render:[NSFileManager.defaultManager fileExistsAtPath:RestartFile(@"session")]]; }
- (void)add:(NSString *)name at:(CGFloat)y action:(SEL)action {
  UIButton *button = [UIButton buttonWithType:UIButtonTypeSystem];
  button.frame = CGRectMake(30,y,300,50); button.accessibilityIdentifier = name;
  [button setTitle:[@"Do " stringByAppendingString:name] forState:UIControlStateNormal];
  [button addTarget:self action:action forControlEvents:UIControlEventTouchUpInside]; [self.view addSubview:button];
}
- (void)render:(BOOL)signedIn {
  for (UIView *view in self.view.subviews) [view removeFromSuperview];
  UILabel *status = [[UILabel alloc] initWithFrame:CGRectMake(30,120,300,50)];
  status.accessibilityIdentifier = @"session.status"; status.text = signedIn ? @"Signed in" : @"Signed out"; [self.view addSubview:status];
  if (!signedIn) { [self add:@"sign-in" at:200 action:@selector(signIn:)]; return; }
  [self add:@"sign-out" at:200 action:@selector(signOut:)];
  [self add:@"sign-out-broken" at:270 action:@selector(signOutBroken:)];
}
- (void)signIn:(id)sender { [self render:[@"1" writeToFile:RestartFile(@"session") atomically:YES encoding:NSUTF8StringEncoding error:nil]]; }
- (void)signOut:(id)sender { [self render:![NSFileManager.defaultManager removeItemAtPath:RestartFile(@"session") error:nil]]; }
// Seeded defect: the screen says signed out, the stored session stays.
- (void)signOutBroken:(id)sender { [self render:NO]; }
@end
@interface AppDelegate : UIResponder <UIApplicationDelegate>
@end
@implementation AppDelegate
@end

@interface SceneDelegate : UIResponder <UIWindowSceneDelegate>
@property(nonatomic, strong) UIWindow *window;
@end
@implementation SceneDelegate
- (void)scene:(UIScene *)scene willConnectToSession:(UISceneSession *)session options:(UISceneConnectionOptions *)options {
  if ([FIXTURE_MODE isEqual:@"restart"]) {
    void (^show)(void) = ^{
      self.window = [[UIWindow alloc] initWithWindowScene:(UIWindowScene *)scene];
      self.window.rootViewController = [Restart new]; [self.window makeKeyAndVisible];
    };
    if ([RestartPlan isEqual:@"block"]) [NSThread sleepForTimeInterval:6];
    if ([RestartPlan isEqual:@"late"]) dispatch_after(dispatch_time(DISPATCH_TIME_NOW, 6 * NSEC_PER_SEC), dispatch_get_main_queue(), show);
    else show();
    if ([RestartPlan isEqual:@"exit-front"]) dispatch_after(dispatch_time(DISPATCH_TIME_NOW, NSEC_PER_SEC), dispatch_get_main_queue(), ^{ _exit(0); });
    return;
  }
  self.window = [[UIWindow alloc] initWithWindowScene:(UIWindowScene *)scene];
  self.window.rootViewController = [Finance new];
  [self.window makeKeyAndVisible];
}
@end
int main(int argc, char **argv) { @autoreleasepool {
  if ([FIXTURE_MODE isEqual:@"restart"]) TakeRestartPlan();
  if ([RestartPlan isEqual:@"exit"]) _exit(0);
  return UIApplicationMain(argc,argv,nil,NSStringFromClass(AppDelegate.class)); } }
