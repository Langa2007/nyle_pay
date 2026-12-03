import 'package:flutter_test/flutter_test.dart';
import 'package:flutter_secure_storage/flutter_secure_storage.dart';
import 'package:nylepay_app/main.dart';
import 'package:shared_preferences/shared_preferences.dart';

void main() {
  test('masks the NylePay account number in display form', () {
    expect(UserProfile.sample().maskedAccountNumber, 'NPY842*****');
  });

  testWidgets('shows NylePay onboarding', (WidgetTester tester) async {
    SharedPreferences.setMockInitialValues({});
    FlutterSecureStorage.setMockInitialValues({});
    await tester.pumpWidget(const NylePayApp());
    await tester.pumpAndSettle();

    expect(find.text('NylePay'), findsOneWidget);
    expect(find.text('Create your NylePay access.'), findsOneWidget);
    expect(find.text('Send email code'), findsOneWidget);
  });
}
